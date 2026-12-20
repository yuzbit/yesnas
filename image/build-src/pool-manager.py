#!/usr/bin/python3
# Saving the boot drive's system: which Btrfs pool and folder its changes go to. Pools themselves are made in YesNAS.
import json
import time
from contextlib import contextmanager
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

from yesnas_config import config_lock, is_usb_config, load_config, save_config

UUID = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}")
DIRECTORY = re.compile(r"\.?[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*")
HOME = ".yesnas"  # hidden folder on the pool holding the system; it can't be renamed or deleted
SYSTEM = f"{HOME}/system"


def command(*args):
    return subprocess.run(args, check=True, text=True, capture_output=True, timeout=45).stdout


def btrfs_pools():
    """All Btrfs file systems: [{uuid, label, size, devices}]; one spanning several drives counts once."""
    devices = json.loads(command("lsblk", "-J", "-b", "-p", "-o", "NAME,FSTYPE,UUID,LABEL,SIZE"))["blockdevices"]
    pools = {}

    def walk(items):
        for item in items:
            if item.get("fstype") == "btrfs" and item.get("uuid"):
                pool = pools.setdefault(item["uuid"], {"uuid": item["uuid"], "label": item.get("label") or "",
                                                       "size": 0, "devices": []})
                if item["name"] not in pool["devices"]:
                    pool["devices"].append(item["name"])
                    pool["size"] += int(item.get("size") or 0)
            walk(item.get("children", []))

    walk(devices)
    return list(pools.values())


def require_uuid(uuid):
    if not isinstance(uuid, str) or not UUID.fullmatch(uuid):
        raise ValueError("Select a Btrfs pool.")
    return uuid


@contextmanager
def open_pool(uuid):
    require_uuid(uuid)
    with tempfile.TemporaryDirectory(dir="/run", prefix="yesnas-pool-") as directory:
        command("btrfs", "device", "scan")
        command("mount", "-t", "btrfs", "-o", "subvolid=5,noatime,compress=zstd", f"UUID={uuid}", directory)
        try:
            yield Path(directory)
        finally:
            command("umount", directory)


def saved_system(uuid):
    """The folder of the system saved on the pool; empty when there is none."""
    with open_pool(uuid) as pool:
        for directory in (SYSTEM, "system"):
            parts = [pool / directory, pool / directory / "rw", pool / directory / "work"]
            if all(p.is_dir() and not p.is_symlink() and p.stat().st_uid == 0 for p in parts):
                return directory
    return ""


@contextmanager
def unlocked(pool):
    """Unlock the .yesnas level while changing it, and lock it again afterwards."""
    home = pool / HOME
    if home.is_dir():
        command("chattr", "-i", str(home))
    try:
        yield
    finally:
        if home.is_dir():
            command("chattr", "+i", str(home))


def remember():
    """Write where the system was found at boot to config.ini, to use it directly next time."""
    state = STATE.read_text().split() if STATE.is_file() else []
    if len(state) != 3 or state[0] != "active" or not is_usb_config():
        return
    with config_lock():
        parser = load_config()
        wanted = {"enabled": "true", "filesystem_uuid": state[1], "directory": state[2]}
        if not parser.has_section("persistence") or dict(parser["persistence"]) != wanted:
            parser["persistence"] = wanted
            save_config(parser)


def activate_persistence(uuid, directory):
    require_uuid(uuid)
    if not isinstance(directory, str) or len(directory) > 120 or not DIRECTORY.fullmatch(directory):
        raise ValueError("Enter a pool-relative directory, such as system.")
    with open_pool(uuid) as pool:
        location = pool / directory
        if location.resolve() != location:
            raise ValueError("The persistence directory cannot use symlinks.")
        with unlocked(pool):
            location.mkdir(mode=0o700, parents=True, exist_ok=True)
        if any(path.name not in ("rw", "work") or path.is_symlink() or not path.is_dir()
               for path in location.iterdir()):
            raise ValueError("Choose an empty directory or an existing YesNAS persistence directory.")
    parser = load_config()
    parser["persistence"] = {"enabled": "true", "filesystem_uuid": uuid, "directory": directory}
    save_config(parser)


def boot_config(path):
    """For a system already saved on a pool: write the config.ini of a new internal boot drive, pointing at where it is saved."""
    state = STATE.read_text().split() if STATE.is_file() else []
    if len(state) != 3 or state[0] != "active":
        raise ValueError("The system isn't saved on a pool yet")
    with config_lock():
        parser = load_config()
    parser["persistence"] = {"enabled": "true", "filesystem_uuid": state[1], "directory": state[2]}
    with open(path, "w", encoding="utf-8") as output:
        parser.write(output)
        output.flush()
        os.fsync(output.fileno())


def disable_persistence():
    parser = load_config()
    if not parser.has_section("persistence"):
        parser.add_section("persistence")
    parser["persistence"]["enabled"] = "false"
    save_config(parser)


STATE = Path("/run/live/yesnas-storage-status")
FOUND = Path("/run/live/yesnas-found")  # saved systems found at boot on a new USB stick: "uuid directory last-used"


def found(uuid):
    """The directory of the saved system found at boot on this pool."""
    require_uuid(uuid)
    for line in FOUND.read_text().splitlines() if FOUND.is_file() else []:
        parts = line.split()
        if len(parts) >= 2 and parts[0] == uuid and DIRECTORY.fullmatch(parts[1]):
            return parts[1]
    raise ValueError("This saved system wasn't found")


def adopt(uuid):
    """Start from the saved system on this pool from the next restart."""
    directory = found(uuid)
    if saved_system(uuid) != directory:
        raise ValueError("This saved system wasn't found")
    if not is_usb_config():
        raise ValueError("The boot USB is not available, so the setting cannot be saved.")
    with config_lock():
        parser = load_config()
        parser["persistence"] = {"enabled": "true", "filesystem_uuid": uuid, "directory": directory}
        save_config(parser)
    PENDING.write_text(f"{uuid} {directory}\n", encoding="ascii")
    PENDING.chmod(0o644)


def forget(uuid):
    """Erase the saved system on this pool, with its Docker data; files in shared folders stay."""
    directory = found(uuid)
    with open_pool(uuid) as pool:
        targets = [directory, f"{directory}-docker"]
        # Docker on Btrfs keeps its layers as subvolumes, which rm can't remove: delete those first, deepest first
        listed = command("btrfs", "subvolume", "list", str(pool))
        subvolumes = [line.split(" path ", 1)[1] for line in listed.splitlines() if " path " in line]
        inside = [path for path in subvolumes if any(path.startswith(target + "/") for target in targets)]
        with unlocked(pool):
            for path in sorted(inside, key=len, reverse=True):
                command("btrfs", "subvolume", "delete", str(pool / path))
            for target in targets:
                if (pool / target).exists() and not (pool / target).is_symlink():
                    command("rm", "-rf", "--one-file-system", str(pool / target))
    rest = [line for line in FOUND.read_text().splitlines() if line.split()[:1] != [uuid]]
    FOUND.write_text("".join(line + "\n" for line in rest), encoding="ascii")
PENDING = Path("/run/live/yesnas-persist-pending")  # YesNAS reads it to say a restart is needed
# Left behind: temporary mode's Docker data (once saved, Docker uses its own folder on the pool), temporary files, the package cache,
# and YesNAS's note of this boot's running time: copied while running, the next boot would read it as a stop without shutting down
SKIP = ("/var/lib/docker/", "/var/lib/containerd/", "/tmp/", "/var/tmp/", "/var/cache/apt/",
        "/home/yesnas/.local/share/yesnas/power.json*")


def overlay_upper():
    """The write layer of this boot: it holds all changes to the system."""
    options = command("findmnt", "-no", "OPTIONS", "--mountpoint", "/").strip().split(",")
    for option in options:
        if option.startswith("upperdir="):
            upper = Path(option.removeprefix("upperdir="))
            if upper.is_dir():
                return upper
    raise ValueError("Cannot find the changes of this boot.")


def stop_database():
    """Stopping postgresql.service returns before the real cluster unit has finished, so stop that too and wait."""
    subprocess.run(["systemctl", "stop", "postgresql@*.service", "postgresql.service"], check=True, timeout=120)
    for _ in range(120):
        if subprocess.run(["pgrep", "-u", "postgres", "-x", "postgres"], capture_output=True).returncode:
            return
        time.sleep(0.5)
    raise ValueError("The database did not stop, nothing was copied.")


def save_system(uuid, directory=SYSTEM, config=None):
    """A pool was chosen in temporary mode: copy the changes since this boot (accounts, settings, database) there and write it to config.ini.
    The database is stopped while copying so it stays whole. After a restart the system starts from the pool with nothing lost.
    config is the config.ini on another boot drive (when installing to an internal drive); without it, the USB stick of this boot."""
    require_uuid(uuid)
    if not isinstance(directory, str) or len(directory) > 120 or not DIRECTORY.fullmatch(directory):
        raise ValueError("Enter a pool-relative directory, such as system.")
    if not STATE.is_file():
        raise ValueError("Only the YesNAS USB system can save itself to a pool.")
    if STATE.read_text().split()[:1] == ["active"]:
        raise ValueError("The system is already kept on a pool.")
    if not config and not is_usb_config():
        raise ValueError("The boot USB is not available, so the setting cannot be saved.")
    upper = overlay_upper()
    with open_pool(uuid) as pool:
        location = pool / directory
        if location.resolve() != location:
            raise ValueError("The persistence directory cannot use symlinks.")
        if directory.startswith(HOME + "/"):
            (pool / HOME).mkdir(mode=0o700, exist_ok=True)
        with unlocked(pool):
            location.mkdir(mode=0o700, parents=True, exist_ok=True)
            (pool / f"{directory}-docker").mkdir(mode=0o711, exist_ok=True)
        if any(path.name not in ("rw", "work") or path.is_symlink() or not path.is_dir()
               for path in location.iterdir()):
            raise ValueError(f"{directory} on this pool is not empty.")
        (location / "rw").mkdir(mode=0o755, exist_ok=True)
        (location / "work").mkdir(mode=0o700, exist_ok=True)
        stop_database()
        try:
            os.sync()
            skip = [f"--exclude={path}" for path in SKIP]
            copied = subprocess.run(["rsync", "-aHAX", "--numeric-ids", "--delete", *skip, f"{upper}/", f"{location}/rw/"],
                                    capture_output=True, text=True, timeout=3600)
            # 24 only means temporary files vanished while copying; not a failure
            if copied.returncode not in (0, 24):
                last = (copied.stderr.strip().splitlines() or ["rsync failed"])[-1]
                raise ValueError(f"Could not copy the system to the pool: {last}")
            os.sync()
        finally:
            subprocess.run(["systemctl", "start", "postgresql.service"], check=False, timeout=120)
    with config_lock():
        parser = load_config()
        parser["persistence"] = {"enabled": "true", "filesystem_uuid": uuid, "directory": directory}
        if config:
            with open(config, "w", encoding="utf-8") as output:
                parser.write(output)
                output.flush()
                os.fsync(output.fileno())
        else:
            save_config(parser)
    PENDING.write_text(f"{uuid} {directory}\n", encoding="ascii")
    PENDING.chmod(0o644)


if __name__ == "__main__":
    # yesnas-persist UUID [--config FILE] | --adopt UUID | --forget UUID: for the YesNAS storage component
    try:
        if sys.argv[1] == "--remember":
            remember()
        elif sys.argv[1] == "--boot-config":
            boot_config(sys.argv[2])
        elif sys.argv[1] == "--adopt":
            adopt(sys.argv[2])
        elif sys.argv[1] == "--forget":
            forget(sys.argv[2])
        else:
            args = sys.argv[1:]
            config = args[args.index("--config") + 1] if "--config" in args else None
            save_system(args[0], config=config)
    except (IndexError, ValueError, OSError, subprocess.SubprocessError) as error:
        detail = getattr(error, "stderr", "") or str(error) or "Usage: yesnas-persist UUID [--config FILE]"
        print(detail.strip().splitlines()[-1], file=sys.stderr)
        sys.exit(1)
