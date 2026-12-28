"""Проверки неподвижного блока прогресса в терминале macOS."""
import errno
import fcntl
import os
from pathlib import Path
import pty
import re
import select
import struct
import subprocess
import sys
import tempfile
import termios
import time

binaries = Path(sys.argv[1]).resolve()


def terminal(program, *args, width=90, code=0):
    master, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 30, width, 0, 0))
    process = subprocess.Popen([binaries / program, *args], stdout=slave, stderr=slave)
    os.close(slave)
    data = bytearray()
    limit = time.monotonic() + 40
    try:
        while True:
            if not select.select([master], [], [], max(0, limit - time.monotonic()))[0]:
                raise TimeoutError(program)
            try:
                chunk = os.read(master, 16384)
            except OSError as exc:
                if exc.errno == errno.EIO:
                    break
                raise
            if not chunk:
                break
            data.extend(chunk)
        assert process.wait(timeout=5) == code, data.decode()
    finally:
        os.close(master)
        if process.poll() is None:
            process.kill()
            process.wait()
    return data.decode()


def check(output, rows, numbers):
    parts = re.split(r"\r\x1b\[(\d+)A\x1b\[J", output)
    assert set(parts[1::2]) == {str(rows)}, output
    assert all(block.count("\n") == rows for block in parts[2:-1:2]), output
    assert not re.search(r"[✓✗] \d\d  ", "".join(parts[:-1]))
    assert re.findall(r"[✓✗] (\d\d)  ", parts[-1]) == numbers, parts[-1]
    return parts[-1]


with tempfile.TemporaryDirectory() as tmp:
    os.chdir(tmp)
    Path("terminal-notifier").symlink_to("/usr/bin/true")
    os.environ.update(TERM="xterm-256color", NO_COLOR="1", PATH=tmp + ":" + os.environ["PATH"])
    numbers = ["01", "02", "03", "04", "05"]
    Path("videos/subs").mkdir(parents=True)
    subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x120:duration=1",
                    "-c:v", "mpeg4", "sample.mp4"], check=True)
    for number in numbers:
        chapter = Path("books", "Том " + number, "Глава 1")
        chapter.mkdir(parents=True)
        (chapter / "01.jpg").write_bytes(b"page")
        os.link("sample.mp4", "videos/" + number + ".mp4")
        if number != "02":
            Path("videos/subs/" + number + ".srt").write_text("1\n00:00:00,000 --> 00:00:01,000\nHello\n\n")
    out = terminal("manga", "--dir", "books", "--full", width=37)
    assert "Глава 1" in check(out, 2, numbers)
    check(terminal("manga", "-d", "books"), 2, [])
    assert not terminal("manga", "-d", "books", "--quiet", "--full")
    args = ("--dir", "videos", "--parallel", "--workers", "2")
    out = terminal("subs", *args, "--keep", "--full", code=1)
    assert "нет субтитров" in check(out, 3, numbers)
    check(terminal("subs", *args, "--out-dir", "ready", code=1), 3, ["02"])
    check(terminal("shot", *args, "--full"), 3, numbers)
    print("Терминал: manga, subs, shot — OK")
