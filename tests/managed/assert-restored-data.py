import argparse
import json
import os
from pathlib import Path
import pwd
import stat
import sys


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("phase", choices=("before", "after"))
    parser.add_argument("data", type=Path)
    parser.add_argument("receipt", type=Path)
    parser.add_argument("service_user")
    args = parser.parse_args()
    service_uid = pwd.getpwnam(args.service_user).pw_uid

    def attributes(relative):
        info = (args.data / relative).lstat()
        return {
            "uid": info.st_uid,
            "gid": info.st_gid,
            "mode": f"{stat.S_IMODE(info.st_mode):04o}",
            "type": stat.S_IFMT(info.st_mode),
        }

    if args.phase == "before":
        paths = ["."]
        for root, directories, files in os.walk(args.data):
            paths.extend(
                str((Path(root) / name).relative_to(args.data))
                for name in directories + files
            )
        snapshot = {path: attributes(path) for path in sorted(paths)}
        if snapshot["."]["type"] != stat.S_IFDIR or not any(
            attrs["type"] == stat.S_IFREG for attrs in snapshot.values()
        ):
            sys.exit("Fixture requires a data directory containing a regular file")
        wrong_owner = [path for path, attrs in snapshot.items() if attrs["uid"] != service_uid]
        if wrong_owner:
            sys.exit(f"Fixture data is not owned by the service user: {wrong_owner}")
        args.receipt.write_text(json.dumps(snapshot, indent=2) + "\n")
        print(f"Recorded ownership and mode for {len(snapshot)} service data paths")
        return

    snapshot = json.loads(args.receipt.read_text())
    differences = []
    for path, expected in snapshot.items():
        try:
            observed = attributes(path)
        except FileNotFoundError:
            differences.append(f"{path}: missing")
            continue
        if observed != expected or observed["uid"] != service_uid:
            differences.append(f"{path}: expected {expected}, got {observed}")
    if differences:
        sys.exit("Restored data attributes differ:\n" + "\n".join(differences))
    print(f"PASS ownership and mode after rollback for {len(snapshot)} service data paths")


if __name__ == "__main__":
    main()
