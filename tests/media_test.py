"""Проверка обеих программ на временных видео. Аргумент — папка со сборками."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

binaries = Path(sys.argv[1]).resolve()


def run(*args, fails=False):
    p = subprocess.run(args, text=True, capture_output=True, timeout=30)
    assert p.returncode == int(fails), (args, p.returncode, p.stdout, p.stderr)
    return p.stdout


def identify(path):
    return json.loads(run("mkvmerge", "-J", str(path)))


def conv_tests():
    Path("subs").mkdir()
    video = Path("1.mp4")
    original = video.read_bytes()
    sub = "1\n00:00:00,000 --> 00:00:01,000\nHello\n\n"
    Path("subs/10.srt").write_text(sub)
    run("conv", fails=True)
    assert not Path("conv/1.mkv").exists()
    Path("subs/1.ru.srt").write_text(sub)
    Path("subs/1.en.srt").write_text(sub)
    run("conv", "-test", fails=True)
    Path("subs/1.srt").write_text(sub)
    run("conv", "--test", "--default-track=false")
    assert not identify("test/1.mkv")["tracks"][-1]["properties"]["default_track"]
    run("conv")
    dest = Path("conv/1.mkv")
    assert video.read_bytes() == original
    assert identify(dest)["container"]["type"] == "Matroska"
    before = dest.read_bytes()
    run("conv", fails=True)
    assert dest.read_bytes() == before
    Path("note.txt").write_text("attachment")
    run("mkvmerge", "-q", "-o", "2.mkv", "1.mp4", "--default-track", "0:yes",
        "subs/1.srt", "--attachment-mime-type", "text/plain", "--attach-file", "note.txt")
    Path("subs/2.RU.SRT").write_text(sub)
    run("conv", "--parallel", "--workers", "2", "--keep", "--out-dir", str(Path("copies").resolve()),
        "--subs-dir", str(Path("subs").resolve()), "--default-track=false")
    assert [t["properties"]["default_track"] for t in identify("copies/2.mkv")["tracks"][1:]] == [True, False]
    video.unlink()
    mkv = Path("2.mkv")
    before = mkv.read_bytes()
    run("conv", "--lang", "not_a_language!", fails=True)
    assert mkv.read_bytes() == before
    run("conv")
    info = identify(mkv)
    assert [t["properties"]["default_track"] for t in info["tracks"][1:]] == [False, True]
    assert info["attachments"][0]["file_name"] == "note.txt"
    assert not list(Path(".").glob(".conv-*"))


def subtitle_defaults_test():
    sub = "subs/1.srt"
    run("mkvmerge", "-q", "-o", "multi.mkv", "2.mkv",
        "--default-track-flag", "0:yes", "--language", "0:eng", sub)
    Path("2.mkv").unlink()
    Path("subs/multi.srt").write_bytes(Path(sub).read_bytes())

    def flags(path):
        return [t["properties"]["default_track"] for t in identify(path)["tracks"]
                if t["type"] == "subtitles"]

    assert flags("multi.mkv") == [False, True, True]
    run("conv", "--keep")
    assert flags("conv/multi.mkv") == [False, False, False, True]

    # Имитируем конфликт после сборки, не меняя поведение mkvmerge -J.
    original = Path("multi.mkv").read_bytes()
    real_merge = shutil.which("mkvmerge")
    real_edit = shutil.which("mkvpropedit")
    wrapper = Path("mkvmerge")
    wrapper.write_text(f"""#!/bin/sh
set -e
"{real_merge}" "$@"
if [ "$1" = "--output" ]; then
    "{real_edit}" "$2" --edit track:s2 --set flag-default=1 --edit track:s4 --set flag-default=0
fi
""")
    wrapper.chmod(0o755)
    noop = Path("mkvpropedit")
    noop.symlink_to("/usr/bin/true")
    try:
        run("conv", fails=True)
        assert Path("multi.mkv").read_bytes() == original
        noop.unlink()
        run("conv")
        assert flags("multi.mkv") == [False, False, False, True]
    finally:
        wrapper.unlink()
        noop.unlink(missing_ok=True)


def video_tests():
    Path("img").mkdir()
    Path("img/old.jpg").write_bytes(b"old")
    out = run("video_extractor", "--full", "--rate", "1")
    assert "Создано JPEG: 4 " in out
    images = list(Path("img").glob("img-*.jpg"))
    assert len(images) == len({p.read_bytes() for p in images}) == 4
    run("video_extractor", fails=True)
    Path("2.MKV").write_bytes(Path("1.mp4").read_bytes())
    run("video_extractor", "--parallel", "--rate", "1/2", "--outdir", "frames")
    assert len(list(Path("frames").glob("*.jpg"))) == 4
    Path("2.MKV").write_bytes(b"broken")
    run("video_extractor", "-rate", "20", "-outdir", "fast", fails=True)
    assert len(list(Path("fast").iterdir())) == 40
    Path("2.MKV").unlink()
    for flag, value in [("--rate", "1/0"), ("--quality", "32"), ("--rate", "NaN")]:
        run("video_extractor", flag, value, fails=True)


with tempfile.TemporaryDirectory() as tmp:
    os.chdir(tmp)
    Path("terminal-notifier").symlink_to("/usr/bin/true")
    os.environ["PATH"] = os.pathsep.join([tmp, str(binaries), os.environ["PATH"]])
    for program in ("conv", "video_extractor"):
        assert (binaries / program).is_file()
        help_text = run(program, "--help")
        assert help_text == run(program, "-h")
        assert "--workers" in help_text and "--parallel" in help_text
        assert all(line.startswith(("  --", "  -h, --help")) for line in help_text.splitlines()[1:])
        run(program, "--parallel", "--workers", "0", fails=True)
        run(program, "ignored.mkv", fails=True)
    run("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i",
        "testsrc2=size=160x120:rate=10:duration=4", "-c:v", "mpeg4", "-g", "30", "1.mp4")
    video_tests()
    conv_tests()
    subtitle_defaults_test()
    print("conv, video_extractor: OK")
