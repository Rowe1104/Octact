"""Windows CI: one process execution, bounded file-only contention handling."""
import _winapi
from contextlib import contextmanager
import msvcrt
import os
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile
import time


class VerificationError(RuntimeError):
    pass


def diagnostic(stage, error):
    return (f"stage={stage} error={type(error).__name__} "
            f"winerror={getattr(error, 'winerror', None)} errno={getattr(error, 'errno', None)}")


@contextmanager
def phase(stage):
    try:
        yield
    except VerificationError:
        raise
    except (OSError, subprocess.SubprocessError, RuntimeError, UnicodeError) as exc:
        message = diagnostic(stage, exc)
        print(message, flush=True)
        raise VerificationError(message) from None


def execute_once(args, timeout, env=None):
    with phase("process-start"):
        process = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                   stderr=subprocess.PIPE, env=env)
    try:
        with phase("process-collect"):
            with process:
                try:
                    out, err = process.communicate(timeout=timeout)
                except BaseException:
                    process.kill()
                    raise
    finally:
        # CPython on Windows waits and closes the pipes on context exit,
        # but normally defers the native process handle to object disposal.
        with phase("process-handle-close"):
            process._handle.Close()
    return subprocess.CompletedProcess(args, process.returncode, out, err)


def identity(path):
    info = path.lstat()
    if (not info.st_ino or info.st_file_attributes & stat.FILE_ATTRIBUTE_REPARSE_POINT
            or not (stat.S_ISDIR(info.st_mode) or stat.S_ISREG(info.st_mode) and info.st_nlink == 1)):
        raise RuntimeError("unverified temporary object")
    return info


def same(path, original):
    if not os.path.samestat(original, identity(path)):
        raise RuntimeError("temporary object changed")


def read_file(path, original):
    # CRT open loses the native sharing-violation code. Keep it and deny
    # replacement while reading. Never follow a substituted reparse point.
    handle = _winapi.CreateFile(str(path), _winapi.GENERIC_READ, 1, 0, _winapi.OPEN_EXISTING, 0x00200000, 0)
    try:
        fd = msvcrt.open_osfhandle(handle, os.O_RDONLY | os.O_BINARY)
    except BaseException:
        _winapi.CloseHandle(handle)
        raise
    with os.fdopen(fd, "rb") as stream:
        if not os.path.samestat(original, os.fstat(fd)):
            raise RuntimeError("unexpected file identity")
        return stream.read()


class Workspace:
    """A fresh directory and one shared contention deadline for its files."""

    def __init__(self, prefix):
        parent = Path(tempfile.gettempdir()).resolve(strict=True)
        self.root = Path(tempfile.mkdtemp(prefix=prefix, dir=parent))
        self.original = identity(self.root)
        self.deadline = None

    def _retry(self, stage, path, original, action, codes):
        # Only idempotent file operations. Never launch, append or flush here.
        if not path.is_relative_to(self.root) or ".." in path.parts:
            raise RuntimeError("outside disposable directory")
        delay = .025
        while True:
            same(self.root, self.original)
            same(path, original)
            try:
                return action()
            except OSError as exc:
                if getattr(exc, "winerror", None) not in codes:
                    raise
                if self.deadline is None:
                    self.deadline = time.monotonic() + 2
                if time.monotonic() + delay >= self.deadline:
                    raise
                print("file contention", diagnostic(stage, exc), flush=True)
                time.sleep(delay)
                if time.monotonic() >= self.deadline:
                    raise
                delay = min(.2, delay * 2)

    def read(self, path, original, stage):
        return self._retry(stage, path, original, lambda: read_file(path, original), (32, 33))

    def cleanup(self):
        def busy(func, name, error):
            path = Path(name)
            # Only retry deletion of an existing object inside our own root.
            # A mapped executable can also deny deletion with WinError 5.
            if (func not in (os.unlink, os.remove, os.rmdir) or not path.is_relative_to(self.root)
                    or getattr(error[1], "winerror", None) not in (5, 32, 33)):
                raise error[1]
            same(self.root, self.original)
            original = identity(path)
            if stat.S_ISREG(original.st_mode) and original.st_file_attributes & stat.FILE_ATTRIBUTE_READONLY:
                raise error[1]
            print("file contention", diagnostic("cleanup", error[1]), flush=True)
            self._retry("cleanup", path, original, lambda: func(name), (5, 32, 33))

        with phase("cleanup"):
            same(self.root, self.original)
            shutil.rmtree(self.root, onerror=busy)
            try:
                self.root.lstat()
            except FileNotFoundError:
                return
            raise RuntimeError("temporary directory remains")


@contextmanager
def workspace(prefix):
    with phase("create"):
        files = Workspace(prefix)
    try:
        yield files
    finally:
        files.cleanup()
