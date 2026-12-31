"""FreeLoop's watch over a sandbox's folders (ENV-012), beside its container and out of its reach.

What a sandbox may not change is mounted read-only in it. That holds for a file and a name:
on a Mac and on Windows .git/CONFIG is .git/config as well, a file that something outside
replaces loses its mount, and one that is not there yet has none. So this tells what the
sandbox does to such files, one JSON line each on its standard error, and FreeLoop, which
sees the files themselves, decides:

  ["ready"]         the folders that matter most are watched
  ["others"]        some of what is done outside the sandbox shows in here too, and with "all"
                    after it, all of it does
  ["there", path]   a guarded name was made or changed, by whomever
  ["touched", path] the sandbox changed something it has read-only
  ["twice", path]   such a file was replaced again before FreeLoop had seen to the first time,
                    where all shows that is done, by whomever
  ["closed", path]  somebody had such a file open for writing and wrote nothing, or nothing
                    that shows: the sandbox can only while it has lost its mount
  ["opened", path]  it opened such a file by another spelling, to read or to write
  ["came", path]    another folder is where such a file was, by whomever, and has its own
  ["shut", path]    a folder cannot be looked into
  ["limit"]         the folders are too many to watch them all
  ["lost"]          so much was done at once that some of it was not seen
  ["now", n]        that was all, up to when it was asked; ["now", n, "more"] when it was to
                    look into every new folder first, and there are too many

Its first line of input says what to watch. One after it is ["again"] when the mounts were made
again, or asks: ["now", n], or ["now", n, "names"] for what is in new folders too.
"""
import ctypes
import errno
import fcntl
import fnmatch
import itertools
import json
import os
import select
import struct
import sys
import termios
import time

MODIFY, ATTRIB, CLOSE_WRITE, OPEN = 0x2, 0x4, 0x8, 0x20
MOVED_FROM, MOVED_TO, CREATE, DELETE = 0x40, 0x80, 0x100, 0x200
Q_OVERFLOW, IGNORED, ISDIR = 0x4000, 0x8000, 0x40000000
# What shows a change. That a file was given rights, or closed after it was open for writing, is
# how Colima can pass on that the user saved it.
WRITES = MODIFY | MOVED_FROM | MOVED_TO | CREATE | DELETE
CHANGES = WRITES | ATTRIB | CLOSE_WRITE
# Of a file itself, by whichever of its names. That it is deleted the kernel also says when it
# lets go of one that was deleted outside the sandbox.
TOUCHES = MODIFY | ATTRIB | CLOSE_WRITE

# What the kernel in here hears of changes made outside the sandbox: nothing, as in most
# virtual machines; that there were some, as Docker Desktop passes on; or all of it, where
# the sandbox runs on the user's own kernel, which tells that a file is made and that whoever
# wrote it closed it.
NOTHING, SOME, ALL = 0, 1, 2

# How a file is that was replaced outside: taken away, there and being written, or there.
GONE, WRITTEN, THERE = 0, 1, 2

# How many files of a folder it looks at before it listens again, and for how many seconds it
# goes into new folders before it answers.
AT_ONCE, AT_MOST = 1000, 5

# The files of the start in the folder "at": FreeLoop makes OUTSIDE when this has started, and
# the sandbox INSIDE. It opens the first by another spelling, and makes AROUND by one of the
# folder's.
OUTSIDE, INSIDE, AROUND = "outside", "inside", "around"

# What a file system may leave out of a name when it compares it: git's list for HFS+.
UNSEEN = dict.fromkeys([*range(0x200C, 0x2010), *range(0x202A, 0x202F), *range(0x206A, 0x2070), 0xFEFF])


def fold(name):
    """name as a file system that ignores case compares it, or wider."""
    return name.translate(UNSEEN).upper().lower()


class Watch:
    def __init__(self, given):
        self.roots, self.kept, self.held = given["roots"], given["kept"], set(given["held"])
        self.top, self.deep = [fold(n) for n in given["top"]], {fold(n) for n in given["deep"]}
        self.skip = {fold(n) for n in given["skip"]}
        self.dos, self.most = given["dos"], given["most"]
        self.at, self.open = given["at"], None
        self.hears, self.heard, self.until = NOTHING, 0, None
        self.libc = ctypes.CDLL(None, use_errno=True)
        self.fd = self.libc.inotify_init1(os.O_CLOEXEC | os.O_NONBLOCK)
        if self.fd < 0:
            sys.exit("the system watches no more files for you: " + os.strerror(ctypes.get_errno()) + " (fs.inotify.max_user_instances)")
        self.folders = {}  # wd: (path, kind), the kinds are those of enter
        self.files = {}  # wd: path
        # The folders to look into, as (path, kind), and those that are read-only, which come last.
        self.queue, self.later = [], []
        self.scan = None  # the folder it is in: (path, kind, the files left)
        self.asks = b""  # what was asked, up to a line that is not whole yet
        self.limited = False
        self.shut = set()
        self.are = {}  # path of a folder in held: which one is there
        self.names = {}  # folder: {folded name: name} of the files it has read-only
        self.above = {}  # folded path of a folder: those of such files anywhere in it
        self.side = {self.at}  # the folders that are watched for these
        for path in self.kept:
            folder, name = os.path.split(path)
            self.names.setdefault(folder, {})[fold(name)] = name
            self.side.add(folder)
            while any(folder.startswith(r + "/") for r in self.roots):
                self.above.setdefault(fold(folder), []).append(path)
                self.side.add(folder)
                folder = os.path.dirname(folder)
        self.loose = {}  # path of one replaced outside: GONE, WRITTEN or THERE
        self.closed = set()  # those of which that was told by their name
        self.said = set()

    def say(self, *what):
        if what not in self.said:
            self.said.add(what)
            print(json.dumps(what), file=sys.stderr, flush=True)

    def add(self, path, mask):
        wd = self.libc.inotify_add_watch(self.fd, os.fsencode(path), mask)
        if wd < 0:
            raise OSError(ctypes.get_errno(), os.strerror(ctypes.get_errno()), path)
        if self.dos:
            # Windows' file sharing has a new inode for every look at a path that nobody has
            # open, and what happens to one is not told of another. Open for good, but for the
            # start's folder, which could not be deleted then.
            fd = os.open(path, os.O_PATH | os.O_CLOEXEC)
            if path == self.at:
                self.open = fd
        return wd

    def start(self):
        for path in self.side:
            self.enter(path, "side")
        for path in self.roots:
            self.enter(path, "top")
            while self.scan:
                self.step()
        self.again()
        self.until = time.monotonic() + 5
        self.say("ready")

    def again(self):
        """Watches what is read-only, which may be other files and folders by now."""
        self.loose.clear()
        self.closed.clear()
        for path in self.kept:
            try:
                self.files[self.add(path, TOUCHES)] = path
            except FileNotFoundError:
                pass
        for path in self.held:
            try:
                st = os.stat(path)
            except OSError:
                continue
            if self.are.get(path) != (st.st_dev, st.st_ino):
                self.are[path] = st.st_dev, st.st_ino
                self.put(path, "held")

    def put(self, path, kind):
        (self.later if kind == "held" else self.queue).append((path, kind))

    def enter(self, path, kind):
        """Watches a folder, then has step look at what is in it, so that nothing comes in between.

        A folder is the "top" of one the sandbox writes, "deep" in it, "held" when it has it
        read-only, or at the "side", watched for the files in names alone.
        """
        self.folders[self.add(path, CHANGES | (OPEN if path in self.names or path == self.at else 0))] = (path, kind)
        if kind != "side":
            self.scan = path, kind, os.scandir(path)

    def guarded(self, kind, name):
        if self.dos and (name[-1:] in " ." or "~" in name or ":" in name):
            return True
        name = fold(name)
        return name in self.deep or (kind == "top" and any(fnmatch.fnmatchcase(name, p) for p in self.top))

    def see(self, folder, kind, name, is_dir):
        path = os.path.join(folder, name)
        if path in self.held:
            kind = "held"
        elif kind != "held" and path not in self.kept and self.guarded(kind, name):
            self.say("there", path)
        if is_dir and (kind == "held" or fold(name) != ".git" and fold(name) not in self.skip):
            self.put(path, "held" if kind == "held" else "deep")

    def step(self):
        """Goes on in the folder it is in, or into the next one."""
        if self.scan:
            path, kind, files = self.scan
            try:
                some = [(e.name, e.is_dir(follow_symlinks=False)) for e in itertools.islice(files, AT_ONCE)]
            except OSError:
                some = []  # it is gone
            for name, is_dir in some:
                self.see(path, kind, name, is_dir)
            if len(some) < AT_ONCE:
                files.close()
                self.scan = None
            return
        path, kind = (self.queue or self.later).pop()
        if len(self.folders) >= self.most:
            self.limit(kind)
            return
        try:
            self.enter(path, kind)
        except OSError as err:
            if err.errno == errno.ENOSPC:  # the kernel watches no more
                self.limit(kind)
            elif err.errno == errno.EACCES:
                self.shut.add(path)
                self.say("shut", path)
            # Else it is gone. Or its path is longer than a program can open, and then what is
            # in there does nothing, and is seen where it arrives when it is moved out.

    def limit(self, kind):
        """There are too many folders. Those that are read-only have their mounts all the same."""
        self.later.clear()
        if kind == "held":
            return
        self.queue.clear()
        if not self.limited:
            self.limited = True
            self.say("limit")

    def leave(self, path):
        """Forgets a folder that was moved or deleted; one moved is entered anew."""
        for wd, (p, _) in list(self.folders.items()):
            if p == path or p.startswith(path + "/"):
                del self.folders[wd]
                self.libc.inotify_rm_watch(self.fd, wd)

    def its(self, mask):
        """Whether a change to what is read-only in the sandbox can only be the sandbox's."""
        return mask & (CLOSE_WRITE if self.hears == SOME else 0 if self.hears == ALL else WRITES)

    def event(self, wd, mask, name):
        if mask & Q_OVERFLOW:
            self.say("lost")
            for path in self.roots:
                self.queue.append((path, "top"))
            return
        if mask & IGNORED:
            self.files.pop(wd, None)
            self.folders.pop(wd, None)
            return
        if wd in self.files:
            # What is done to a file by its name is told of that first.
            path = self.files[wd]
            if self.its(mask) or mask & CLOSE_WRITE and self.hears == NOTHING and path not in self.closed:
                self.say("touched", path)
            if mask & CLOSE_WRITE:
                self.closed.discard(path)
            return
        if wd not in self.folders or not name:
            return
        folder, kind = self.folders[wd]
        path = os.path.join(folder, name)
        if folder == self.at:
            if name == OUTSIDE:
                if self.until and time.monotonic() < self.until:
                    self.heard |= mask
                    if self.heard & WRITES:
                        self.hears = ALL if self.heard & CREATE and self.heard & CLOSE_WRITE else SOME
                        self.say("others", *(["all"] if self.hears == ALL else []))
            elif name in (INSIDE, AROUND):
                self.say("there", path)
            elif mask & OPEN and fold(name) == OUTSIDE:
                self.say("opened", path)
            return
        real = self.names.get(folder, {}).get(fold(name))
        if real is not None:
            self.known(os.path.join(folder, real), name == real, mask)
            return
        if kind == "held" and self.its(mask):
            self.say("touched", path)
        if mask & ISDIR and mask & (MOVED_FROM | DELETE):
            self.leave(path)
        if path in self.shut and mask & ATTRIB:
            self.shut.discard(path)
            self.put(path, "held" if kind == "held" else "deep")
        if mask & (CREATE | MOVED_TO):
            for kept in self.above.get(fold(path), ()) if mask & ISDIR else ():
                self.say("came", kept)
            if kind != "side":
                self.see(folder, kind, name, bool(mask & ISDIR))
        elif kind not in ("side", "held") and path not in self.held and mask & (WRITES | CLOSE_WRITE) and self.guarded(kind, name):
            self.say("there", path)

    def known(self, path, by_its_name, mask):
        """Something happened to a file the sandbox has read-only."""
        if not by_its_name:
            self.say("touched" if mask & CHANGES else "opened", path)
        elif self.its(mask):
            self.say("touched", path)
        elif mask & CLOSE_WRITE and self.hears == NOTHING:
            self.closed.add(path)
            self.say("closed", path)
        elif self.hears == ALL:
            # Whoever replaces it writes it once, before or after giving it the name. Written
            # after that, while its mount is gone, it was written by the sandbox.
            now = self.loose.get(path)
            if mask & (MOVED_TO | DELETE | MOVED_FROM):
                if now in (WRITTEN, THERE):
                    self.say("twice", path)
                self.loose[path] = THERE if mask & MOVED_TO else GONE
            if mask & CREATE:
                self.loose[path] = WRITTEN
            if mask & CLOSE_WRITE and now == WRITTEN:
                self.loose[path] = THERE
            elif mask & CLOSE_WRITE and now is not None:
                self.say("touched", path)

    def run(self):
        self.start()
        poll = select.poll()
        poll.register(self.fd, select.POLLIN)
        poll.register(0, select.POLLIN)
        # FreeLoop's end closing ends this too.
        poll.register(sys.stderr, select.POLLERR | select.POLLHUP)
        while True:
            for fd, what in poll.poll(0 if self.scan or self.queue or self.later else None):
                if fd == 0 and what & select.POLLIN:
                    data = os.read(0, 1 << 16)
                    if data:
                        self.asked(data)
                        continue
                if fd != self.fd:
                    return
                self.read()
            if self.scan or self.queue or self.later:
                self.step()

    def asked(self, data):
        if self.open is not None:
            os.close(self.open)
            self.open = None
        *lines, self.asks = (self.asks + data).split(b"\n")
        for what, *more in map(json.loads, lines):
            if what == "again":
                self.again()
                continue
            # What there is to hear by now, and no more: there may be no end to it.
            left = struct.unpack("i", fcntl.ioctl(self.fd, termios.FIONREAD, bytes(4)))[0]
            while left > 0 and (got := self.read()):
                left -= got
            until = time.monotonic() + AT_MOST
            while more[1:] and (self.scan or self.queue) and time.monotonic() < until:
                self.step()
            self.say("now", more[0], *(["more"] if more[1:] and (self.scan or self.queue) else []))

    def read(self):
        """Takes what the kernel has to tell, and returns how many bytes that were."""
        try:
            data = os.read(self.fd, 1 << 20)
        except BlockingIOError:
            return 0
        self.said.clear()
        at = 0
        while at < len(data):
            wd, mask, _, size = struct.unpack_from("iIII", data, at)
            name = data[at + 16 : at + 16 + size].split(b"\0", 1)[0]
            at += 16 + size
            self.event(wd, mask, os.fsdecode(name))
        return len(data)


def first_line():
    line = bytearray()
    while not line.endswith(b"\n"):
        # Not one byte more than there is: what comes after it is for run.
        got = os.read(0, 1 << 16)
        if not got:
            sys.exit("FreeLoop said nothing")
        line += got
    return json.loads(line)


if __name__ == "__main__":
    try:
        Watch(first_line()).run()
    except (BrokenPipeError, KeyboardInterrupt):
        pass
