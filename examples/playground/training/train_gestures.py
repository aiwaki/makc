#!/usr/bin/env python3
"""Train and evaluate a gesture model from pattern-check -features output."""

import argparse
import json
from pathlib import Path
import re
import sys

import numpy as np
from sklearn.model_selection import GroupShuffleSplit
from sklearn.neural_network import MLPClassifier
from sklearn.preprocessing import StandardScaler
from sklearn.utils.class_weight import compute_sample_weight


MARGIN = 0.10
FEATURE_COUNT = 48


def read_features(source):
    rows = []
    for i, line in enumerate(source, 1):
        if i > 50_000 or len(line) > 64 * 1024:
            raise ValueError("training input exceeds the record or line limit")
        row = json.loads(line)
        name, session = row["label"], row["session"]
        features = np.asarray(row["features"], dtype=float)
        if not re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", name) or not session.strip():
            raise ValueError(f"row {i}: invalid label or session")
        if features.shape != (FEATURE_COUNT,) or not np.all(np.abs(features) <= 1.000001):
            raise ValueError(f"row {i}: expected 48 normalized, finite features")
        rows.append((name, session, features))
    if not rows:
        raise ValueError("no training strokes")
    labels, groups, features = zip(*rows)
    if len(set(groups)) < 5 or not (3 <= len(set(labels)) <= 17) or "other" not in labels:
        raise ValueError("need at least five groups, two gestures, and an other class")
    return np.stack(features), np.asarray(labels), np.asarray(groups)


def split_groups(x, y, groups):
    dev, test = next(GroupShuffleSplit(n_splits=1, test_size=0.25, random_state=41).split(x, y, groups))
    train, calibration = next(
        GroupShuffleSplit(n_splits=1, test_size=0.25, random_state=42).split(x[dev], y[dev], groups[dev])
    )
    train, calibration = dev[train], dev[calibration]
    classes = set(y)
    for indices in (train, calibration, test):
        if set(y[indices]) != classes:
            raise ValueError("each split needs every class; collect each gesture in more independent groups")
    return train, calibration, test


def temporal_channels(x):
    p = x.reshape(-1, 24, 2)
    channels = [x]
    for step in (1, 3):
        diff = p[:, step:] - p[:, :-step]
        tangent = diff / np.maximum(np.linalg.norm(diff, axis=2, keepdims=True), 1e-8)
        a, b = tangent[:, :-1], tangent[:, 1:]
        turn = a[..., 0] * b[..., 1] - a[..., 1] * b[..., 0]
        channels.extend([tangent.reshape(len(x), -1), turn, np.sum(a * b, axis=2)])
    return np.concatenate(channels, axis=1)


def fit_mlp(x, y):
    model = MLPClassifier(hidden_layer_sizes=(32,), solver="lbfgs", max_iter=500, random_state=41)
    return model.fit(x, y, sample_weight=compute_sample_weight("balanced", y))


def model_data(model, threshold, scaler=None):
    w, b = model.coefs_[0], model.intercepts_[0]
    if scaler is not None:
        # Fold the training-only normalization into the first affine layer.
        w = w / scaler.scale_[:, None]
        b = b - scaler.mean_ @ w
    return {
        "format": "makc-gesture-mlp-v1" if scaler is None else "makc-gesture-mlp-turns-v1",
        "labels": model.classes_.tolist(),
        "hiddenWeights": w.T.tolist(),
        "hiddenBias": b.tolist(),
        "outputWeights": model.coefs_[1].T.tolist(),
        "outputBias": model.intercepts_[1].tolist(),
        "threshold": threshold,
        "margin": MARGIN,
    }


def model_scores(model, x):
    probabilities = model.predict_proba(x)
    ordered = np.argsort(probabilities, axis=1)
    top = ordered[:, -1]
    scores = probabilities[np.arange(len(x)), top]
    seconds = probabilities[np.arange(len(x)), ordered[:, -2]]
    labels = model.classes_[top]
    eligible = (labels != "other") & (scores - seconds >= MARGIN)
    return labels, scores, eligible


def template_scores(x_train, y_train, x):
    labels = sorted(set(y_train) - {"other"})
    prototypes = []
    for label in labels:
        candidates = x_train[y_train == label]
        center = candidates.mean(axis=0)
        prototypes.append(candidates[np.argmin(np.sum((candidates - center) ** 2, axis=1))])
    delta = x.reshape(-1, 1, 24, 2) - np.asarray(prototypes).reshape(1, -1, 24, 2)
    distances = np.linalg.norm(delta, axis=-1).mean(axis=-1)
    ordered = np.argsort(distances, axis=1)
    best = distances[np.arange(len(x)), ordered[:, 0]]
    second = distances[np.arange(len(x)), ordered[:, 1]]
    return np.asarray(labels)[ordered[:, 0]], 1 - best, second - best >= 0.015


def metrics(actual, predicted, accepted):
    negative = actual == "other"
    hits = accepted & (actual == predicted) & ~negative
    return {
        "known": int((~negative).sum()),
        "other": int(negative.sum()),
        "accepted": int(accepted.sum()),
        "correct": int(hits.sum()),
        "falseOther": int((accepted & negative).sum()),
        "recall": float(hits.sum() / (~negative).sum()),
        "falseAcceptRate": float((accepted & negative).sum() / negative.sum()),
    }


def calibrate(actual, predictions, budget):
    labels, scores, eligible = predictions
    best = None
    for threshold in np.unique(np.append(np.clip(scores, 0, 1), [0, 1])):
        result = metrics(actual, labels, eligible & (scores >= threshold))
        if result["falseAcceptRate"] > budget:
            continue
        rank = (result["recall"], -result["falseAcceptRate"], -result["accepted"], threshold)
        if best is None or rank > best:
            best = rank
    if best is None:
        raise ValueError("no calibration threshold meets the false-accept budget")
    return float(best[-1])


def evaluate(y, predictions, threshold):
    labels, scores, eligible = predictions
    return metrics(y, labels, eligible & (scores >= threshold))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--false-accept", type=float, default=0.05)
    parser.add_argument("--representation", choices=("coordinates", "turns"), default="coordinates")
    args = parser.parse_args()
    if not 0 <= args.false_accept < 1:
        parser.error("false-accept must be in [0, 1)")
    try:
        x, y, groups = read_features(sys.stdin)
        train, calibration, test = split_groups(x, y, groups)
        z, scaler = x, None
        if args.representation == "turns":
            z = temporal_channels(x)
            scaler = StandardScaler().fit(z[train])
            z = scaler.transform(z)
        model = fit_mlp(z[train], y[train])
        threshold = calibrate(y[calibration], model_scores(model, z[calibration]), args.false_accept)
        baseline = calibrate(
            y[calibration], template_scores(x[train], y[train], x[calibration]), args.false_accept
        )
    except (ValueError, KeyError) as error:
        parser.exit(1, f"train_gestures: {error}\n")

    args.out.write_text(json.dumps(model_data(model, threshold, scaler), separators=(",", ":")) + "\n", encoding="utf-8")
    print(json.dumps({
        "representation": args.representation,
        "groups": {
            "train": len(set(groups[train])),
            "calibration": len(set(groups[calibration])),
            "test": len(set(groups[test])),
        },
        "calibrationFalseAcceptBudget": args.false_accept,
        "test": {
            "model": evaluate(y[test], model_scores(model, z[test]), threshold),
            "geometry": evaluate(y[test], template_scores(x[train], y[train], x[test]), baseline),
        },
    }, indent=2))


if __name__ == "__main__":
    main()
