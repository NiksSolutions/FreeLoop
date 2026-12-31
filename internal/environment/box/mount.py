"""Makes mounts of a sandbox's container again (ENV-012).

A mount goes when something outside the sandbox replaces the file it is on, as git config
and many editors do, and the sandbox could write what is there now. This runs for a moment
in a container that shares the sandbox's processes and no more. It reads one JSON object:

  again   whether all of the mounts are made again, or only those that are gone
  mounts  [path, how, size, seconds]: how is "ro" for the path itself read-only, "rw" for a
          folder that is written and keeps its place, or the empty file or folder that covers
          it; size and seconds, when it was changed, are those of what is there now, size -1
          for a folder

and writes one: "made", the paths it mounted, "held", those a program of the sandbox has open
for writing, and "names", those that have a second name.
"""
import ctypes
import json
import os
import re
import sys
import time

MS_RDONLY, MS_REMOUNT, MS_BIND, MNT_DETACH = 1, 32, 4096, 2
# Flags of a file system that a mount of it has to keep where Docker runs without root.
MS_NOSUID, MS_NODEV, MS_NOEXEC = 2, 4, 8

libc = ctypes.CDLL(None, use_errno=True)
libc.mount.argtypes = [ctypes.c_char_p, ctypes.c_char_p, ctypes.c_char_p, ctypes.c_ulong, ctypes.c_void_p]
libc.umount2.argtypes = [ctypes.c_char_p, ctypes.c_int]


def mount(what, path, flags):
    if libc.mount(what, path, None, flags, None) != 0:
        err = ctypes.get_errno()
        raise OSError(err, os.strerror(err), path)


def mounted():
    """The mount points there are, and whether each is read-only."""
    at = {}
    with open("/proc/self/mountinfo", "rb") as f:
        for line in f:
            part = line.split(b" ")
            point = re.sub(rb"\\([0-7]{3})", lambda m: bytes([int(m[1], 8)]), part[4])
            at[os.fsdecode(point)] = b"ro" in part[5].split(b",")
    return at


def look(path):
    try:
        return os.lstat(path)
    except (FileNotFoundError, NotADirectoryError):
        return None


def settled(path, size, seconds):
    """Waits until the path leads to what is there now, which file sharing says late."""
    for _ in range(40):
        st = look(path)
        if st and int(st.st_mtime) == seconds and size in (-1, st.st_size):
            return True
        time.sleep(0.1)
    return look(path) is not None


def held(files):
    """Which of files, by device and inode, a program has open or mapped for writing."""
    found = set()
    for pid in filter(str.isdigit, os.listdir("/proc")):
        try:
            for fd in os.listdir(f"/proc/{pid}/fd"):
                st = os.stat(f"/proc/{pid}/fd/{fd}")
                path = files.get((st.st_dev, st.st_ino))
                if path is None:
                    continue
                with open(f"/proc/{pid}/fdinfo/{fd}", "rb") as info:
                    flags = next(int(line.split()[1], 8) for line in info if line.startswith(b"flags:"))
                if flags & 3 != os.O_RDONLY:
                    found.add(path)
            with open(f"/proc/{pid}/maps", "rb") as maps:
                for line in maps:
                    part = line.split(maxsplit=5)
                    major, minor = part[3].split(b":")
                    path = files.get((os.makedev(int(major, 16), int(minor, 16)), int(part[4])))
                    if path is not None and part[1][1:2] == b"w" and part[1][3:4] == b"s":
                        found.add(path)
        except (FileNotFoundError, ProcessLookupError):
            continue  # it ended
    return sorted(found)


def main():
    given = json.load(sys.stdin)
    os.setns(os.open("/proc/1/ns/mnt", os.O_RDONLY), os.CLONE_NEWNS)
    # What is imported from here on would be the sandbox's own.
    sys.meta_path.clear()
    os.chdir("/")
    out = {"made": [], "held": [], "names": []}
    # A folder before what is in it, whose mounts go with its own.
    mounts = sorted(given["mounts"])
    if not given["again"]:
        # Looking has the kernel notice a file that was replaced.
        for path, *_ in mounts:
            look(path)
        there = mounted()
        mounts = [m for m in mounts if m[0] not in there]
    files = {}
    for path, how, size, seconds in mounts:
        name = os.fsencode(path)
        libc.umount2(name, MNT_DETACH)  # fails where nothing is mounted any more
        if not settled(path, size, seconds):
            continue  # gone again: there is nothing to keep
        st = os.lstat(path)
        if how == "ro" and size >= 0:
            files[(st.st_dev, st.st_ino)] = path
            if st.st_nlink > 1:
                out["names"].append(path)
        mount(name if how in ("ro", "rw") else os.fsencode(how), name, MS_BIND)
        has = os.statvfs(path).f_flag
        # It has the flags of the mount it was made in, and what is written may be in one that
        # is read-only.
        if how != "rw" or has & MS_RDONLY:
            flags = has & (MS_NOSUID | MS_NODEV | MS_NOEXEC) | (0 if how == "rw" else MS_RDONLY)
            mount(None, name, MS_BIND | MS_REMOUNT | flags)
        out["made"].append(path)
    if files:
        out["held"] = held(files)
    print(json.dumps(out))


main()
