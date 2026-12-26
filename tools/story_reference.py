"""Project an authorized R07 snapshot onto a private draft reference."""
import argparse
import json
import re
import sys


def project(snapshot, scope):
    result = {}
    for key, expected in zip(("world_id", "timeline_id", "timeline_epoch"), scope, strict=True):
        if not expected or expected != expected.strip() or snapshot[key] != expected:
            raise ValueError("unexpected " + key)
        result[key] = expected
    seq = snapshot["state_seq"]
    digest = snapshot["state_hash"]
    if type(seq) is not int or not 0 <= seq < 2**64:
        raise ValueError("invalid sequence")
    if not isinstance(digest, str) or not re.fullmatch("[0-9a-f]{64}", digest):
        raise ValueError("invalid state hash")
    if not isinstance(snapshot["state"], dict):
        raise ValueError("missing snapshot state")
    return dict(result, format="world-draft/1", state_hash=digest, state_seq=seq,
                from_event_seq=seq, to_event_seq=seq)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for field in ("world", "timeline", "epoch"):
        parser.add_argument(field)
    args = parser.parse_args()
    try:
        print(json.dumps(project(json.load(sys.stdin), (args.world, args.timeline, args.epoch))))
    except (ValueError, TypeError, KeyError) as error:
        sys.exit(f"Rejected snapshot: {error}")
