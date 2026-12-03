#!/usr/bin/env python3
"""Compare geometry, learned features, and agreement on held-out participants."""

import argparse
import json
import sys

import numpy as np
from sklearn.preprocessing import StandardScaler

from train_gestures import calibrate, evaluate, fit_mlp, model_scores, read_features, template_scores, temporal_channels


def require_geometry(learned, geometry, threshold):
    labels, scores, eligible = learned
    geometry_labels, geometry_scores, geometry_eligible = geometry
    agree = (labels == geometry_labels) & geometry_eligible & (geometry_scores >= threshold)
    return labels, scores, eligible & agree


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--false-accept", type=float, default=0.05)
    args = parser.parse_args()
    if not 0 <= args.false_accept < 1:
        parser.error("false-accept must be in [0, 1)")
    x, y, groups = read_features(sys.stdin)
    feature_sets = {"coordinates": x, "turns": temporal_channels(x)}
    people = sorted(set(groups))
    totals = {
        name: {key: 0 for key in ("known", "other", "accepted", "correct", "falseOther")}
        for name in (*feature_sets, "geometry", "hybrid")
    }

    for i, subject in enumerate(people):
        test = groups == subject
        cal = np.isin(groups, [people[(i + 1) % len(people)], people[(i + 2) % len(people)]])
        train = ~(test | cal)
        if any(set(y[subset]) != set(y) for subset in (train, cal, test)):
            parser.error("each participant fold needs all labels in training, calibration, and test")
        geometry_cal = template_scores(x[train], y[train], x[cal])
        geometry_test = template_scores(x[train], y[train], x[test])
        geometry_threshold = calibrate(y[cal], geometry_cal, args.false_accept)
        fold = {}
        for name, features in feature_sets.items():
            scaler = StandardScaler().fit(features[train])
            model = fit_mlp(scaler.transform(features[train]), y[train])
            learned_cal = model_scores(model, scaler.transform(features[cal]))
            learned_test = model_scores(model, scaler.transform(features[test]))
            threshold = calibrate(y[cal], learned_cal, args.false_accept)
            fold[name] = evaluate(y[test], learned_test, threshold)
            if name == "turns":
                hybrid_cal = require_geometry(learned_cal, geometry_cal, geometry_threshold)
                hybrid_test = require_geometry(learned_test, geometry_test, geometry_threshold)
                hybrid_threshold = calibrate(y[cal], hybrid_cal, args.false_accept)
                fold["hybrid"] = evaluate(y[test], hybrid_test, hybrid_threshold)
        fold["geometry"] = evaluate(y[test], geometry_test, geometry_threshold)
        for name, result in fold.items():
            for key in totals[name]:
                totals[name][key] += result[key]

    for result in totals.values():
        result["recall"] = result["correct"] / result["known"]
        result["falseAcceptRate"] = result["falseOther"] / result["other"]
    print(json.dumps({"heldOutGroups": len(people), "calibrationBudget": args.false_accept, "results": totals}, indent=2))


if __name__ == "__main__":
    main()
