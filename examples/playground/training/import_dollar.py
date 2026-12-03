#!/usr/bin/env python3
"""Convert the UW $1 gesture XML archive into labeled, offline strokes."""

import argparse
import json
import re
import sys
import xml.etree.ElementTree as ET
import zipfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive")
    parser.add_argument("--gesture", action="append", dest="gestures")
    args = parser.parse_args()
    targets = set(args.gestures or ("caret", "check"))
    if len(targets) < 2:
        parser.error("select at least two gesture classes")

    collected = set()
    with zipfile.ZipFile(args.archive) as source:
        for item in sorted(source.infolist(), key=lambda entry: entry.filename):
            name = re.fullmatch(r"xml_logs/(s\d+[^/]*)/[^/]+/([a-z_-]+)\d+\.xml", item.filename)
            if not name or "pilot" in name[1] or item.file_size > 512 * 1024:
                continue
            gesture = ET.fromstring(source.read(item))
            points = [
                {"x": int(point.attrib["X"]), "y": int(point.attrib["Y"])}
                for point in gesture.iter("Point")
            ]
            if len(points) < 3 or len(points) > 4096:
                continue
            span = max(max(p[axis] for p in points) - min(p[axis] for p in points) for axis in ("x", "y"))
            if span < 24:
                continue
            label = name[2] if name[2] in targets else "other"
            collected.add(label)
            print(json.dumps({"session": name[1], "label": label, "points": points}, separators=(",", ":")))
    if collected != targets | {"other"}:
        sys.exit("archive did not provide all selected classes and negative examples")


if __name__ == "__main__":
    main()
