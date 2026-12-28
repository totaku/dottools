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


def subs_tests():
    folder = Path("Fool night")
    folder.mkdir()
    (folder / "01.cbz").touch()
    out = run("subs", "--dir", str(folder))
    assert "нет видео MKV или MP4" in out and "manga --dry-run" in out
    assert not run("subs", "-d", str(folder), "--quiet")
    (folder / "01.mkv").touch()
    for name, expected in [("subs", "01.srt"), ("01.mkv", "не является папкой")]:
        result = subprocess.run(["subs", "-d", str(folder), "--subs-dir", name],
                                text=True, capture_output=True, timeout=10)
        assert result.returncode == 1 and expected in result.stderr, result
        assert "--subs-dir" in result.stderr and "no such file" not in result.stderr
    assert not (folder / "subs").exists()

    Path("subs").mkdir()
    video = Path("1.mp4")
    original = video.read_bytes()
    sub = "1\n00:00:00,000 --> 00:00:01,000\nHello\n\n"
    Path("subs/10.srt").write_text(sub)
    run("subs", fails=True)
    assert not Path("conv/1.mkv").exists()
    Path("subs/1.ru.srt").write_text(sub)
    Path("subs/1.en.srt").write_text(sub)
    run("subs", "-test", fails=True)
    Path("subs/1.srt").write_text(sub)
    run("subs", "--test", "--default-track=false")
    assert not identify("test/1.mkv")["tracks"][-1]["properties"]["default_track"]
    run("subs")
    dest = Path("conv/1.mkv")
    assert video.read_bytes() == original
    assert identify(dest)["container"]["type"] == "Matroska"
    before = dest.read_bytes()
    run("subs", fails=True)
    assert dest.read_bytes() == before
    Path("note.txt").write_text("attachment")
    run("mkvmerge", "-q", "-o", "2.mkv", "1.mp4", "--default-track", "0:yes",
        "subs/1.srt", "--attachment-mime-type", "text/plain", "--attach-file", "note.txt")
    Path("subs/2.RU.SRT").write_text(sub)
    run("subs", "--parallel", "--workers", "2", "--keep", "--out-dir", str(Path("copies").resolve()),
        "--subs-dir", str(Path("subs").resolve()), "--default-track=false")
    assert [t["properties"]["default_track"] for t in identify("copies/2.mkv")["tracks"][1:]] == [True, False]
    video.unlink()
    mkv = Path("2.mkv")
    before = mkv.read_bytes()
    run("subs", "--lang", "not_a_language!", fails=True)
    assert mkv.read_bytes() == before
    run("subs")
    info = identify(mkv)
    assert [t["properties"]["default_track"] for t in info["tracks"][1:]] == [True, False]
    assert info["attachments"][0]["file_name"] == "note.txt"
    assert not list(Path(".").glob(".subs-*"))


def default_first_test():
    folder = Path("ready")
    folder.mkdir()
    video = folder / "01.mkv"
    sub = Path("translation.srt")
    sub.write_text("1\n00:00:00,000 --> 00:00:01,000\nHello\n\n")
    font = "/System/Library/Fonts/Supplemental/Arial.ttf"
    run("mkvmerge", "-q", "-o", str(video), "1.mp4",
        "--language", "0:eng", "--default-track-flag", "0:no", "--forced-display-flag", "0:yes", str(sub),
        "--language", "0:rus", "--default-track-flag", "0:no", str(sub),
        "--language", "0:rus", "--default-track-flag", "0:yes", str(sub),
        "--attachment-mime-type", "font/ttf", "--attach-file", font)
    (folder / "01.mp4").write_bytes(b"ignore")
    args = ("subs", "-d", str(folder), "--default-first")
    assert "--default-first" in run("subs", "--help")
    original = video.read_bytes()
    before = identify(video)
    for extra in [("--remove-subs", "all"), ("--audio-lang", "jpn"), ("--default-track=false",), ("--multi",)]:
        run(*args, *extra, fails=True)
    assert "3 → 1" in run(*args, "--dry-run")
    assert video.read_bytes() == original and not (folder / "conv").exists()
    run(*args, "--keep")
    assert video.read_bytes() == original
    run(*args)
    for path in [video, folder / "conv/01.mkv"]:
        after = identify(path)
        tracks = [t["properties"] for t in after["tracks"][1:]]
        assert [t["uid"] for t in tracks] == [before["tracks"][i]["properties"]["uid"] for i in (3, 1, 2)]
        assert [t["default_track"] for t in tracks] == [True, False, False]
        assert [t["forced_track"] for t in tracks] == [False, True, False]
        assert after["attachments"] == before["attachments"]
    saved = video.read_bytes()
    run(*args)
    assert video.read_bytes() == saved
    run("mkvpropedit", str(video), "--edit", "track:s1", "--set", "flag-default=0")
    saved = video.read_bytes()
    run(*args)
    assert video.read_bytes() == saved
    run("mkvpropedit", str(video), "--edit", "track:s2", "--set", "flag-default=1",
        "--edit", "track:s3", "--set", "flag-default=1")
    saved = video.read_bytes()
    run(*args, fails=True)
    assert video.read_bytes() == saved


def subtitle_defaults_test():
    sub = "subs/1.srt"
    run("mkvmerge", "-q", "-o", "multi.mkv", "2.mkv",
        "--default-track-flag", "0:yes", "--language", "0:eng", sub)
    Path("2.mkv").unlink()
    Path("subs/multi.srt").write_bytes(Path(sub).read_bytes().replace(b"Hello", b"New"))

    def flags(path):
        return [t["properties"]["default_track"] for t in identify(path)["tracks"]
                if t["type"] == "subtitles"]

    assert flags("multi.mkv") == [True, False, True]
    run("subs", "--keep")
    assert flags("conv/multi.mkv") == [True, False, False, False]

    # Имитируем конфликт после сборки, не меняя поведение mkvmerge -J.
    original = Path("multi.mkv").read_bytes()
    real_merge = shutil.which("mkvmerge")
    real_edit = shutil.which("mkvpropedit")
    wrapper = Path("mkvmerge")
    wrapper.write_text(f"""#!/bin/sh
set -e
"{real_merge}" "$@"
if [ "$1" = "--output" ]; then
    "{real_edit}" "$2" --edit track:s2 --set flag-default=1 --edit track:s1 --set flag-default=0
fi
""")
    wrapper.chmod(0o755)
    noop = Path("mkvpropedit")
    noop.symlink_to("/usr/bin/true")
    try:
        run("subs", fails=True)
        assert Path("multi.mkv").read_bytes() == original
        noop.unlink()
        run("subs")
        assert flags("multi.mkv") == [True, False, False, False]
    finally:
        wrapper.unlink()
        noop.unlink(missing_ok=True)


def video_tests():
    Path("img").mkdir()
    Path("img/old.jpg").write_bytes(b"old")
    out = run("shot", "--full", "--rate", "1")
    assert "4 кадра" in out and "160×120" in out and "MPEG4" in out
    assert "Средний кадр" in out and "Итоги" in out and "00:04" in out
    assert "\x1b" not in out and out.count("1.mp4") == 1
    assert run("shot", "--quiet", "--full", "--out-dir", "silent") == ""
    preview = run("shot", "--dry-run", "--out-dir", "preview")
    assert "Файлы не записаны" in preview and not Path("preview").exists()
    images = list(Path("img").glob("img-*.jpg"))
    assert len(images) == len({p.read_bytes() for p in images}) == 4
    run("shot", fails=True)
    Path("2.MKV").write_bytes(Path("1.mp4").read_bytes())
    out = run("shot", "--parallel", "--rate", "1/2", "--outdir", "frames")
    assert out.count("2 кадра") == 2 and "2 из 2" in out and "Средний кадр" not in out
    assert len(list(Path("frames").glob("*.jpg"))) == 4
    Path("2.MKV").write_bytes(b"broken")
    run("shot", "-rate", "20", "-outdir", "fast", fails=True)
    assert len(list(Path("fast").iterdir())) == 40
    quiet = subprocess.run(["shot", "--quiet", "--parallel", "--out-dir", "qerrors"],
                           text=True, capture_output=True, timeout=30)
    assert quiet.returncode == 1 and not quiet.stdout
    assert "2.MKV" in quiet.stderr and "1.mp4" not in quiet.stderr
    Path("2.MKV").unlink()
    for flag, value in [("--rate", "1/0"), ("--quality", "32"), ("--rate", "NaN")]:
        run("shot", flag, value, fails=True)


def advanced_tests():
    for name in ("subs", "manga", "shot"):
        assert name in run(name, "--version")
    root = Path("video")
    root.mkdir()
    shutil.copy("1.mp4", root / "clip.mp4")
    args = ("shot", "--dir", str(root), "--start", "00:01", "--end", "3",
            "--count", "3", "--format", "png", "--timestamps", "--contact-sheet",
            "--width", "80", "--out-dir", "cut")
    run(*args, "--dry-run")
    assert not (root / "cut").exists()
    out = run(*args)
    assert "3 кадра" in out and "листов: 1" in out
    assert len(list((root / "cut").glob("*.png"))) == 3
    first = root / "cut/img-e01-001-00-00-01.000.png"
    assert int.from_bytes(first.read_bytes()[16:20], "big") == 80
    assert (root / "cut/img-e01-sheet-001.jpg").exists()
    run("shot", "-d", str(root), "--scene", "--format", "webp")
    assert (root / "img/img-e01-001.webp").read_bytes()[8:12] == b"WEBP"
    run("shot", "-d", str(root), "--count", "2", "--rate", "1", fails=True)
    run("shot", "-d", str(root), "--count", "41", fails=True)
    pages = root / "pages"
    pages.mkdir()
    shutil.copy(first, pages / "cover.png")
    run("manga", "-d", str(pages), "--out-dir", "ready", "--dry-run")
    assert not (pages / "ready").exists()
    run("manga", "-d", str(pages), "--out-dir", "ready")
    assert (pages / "ready/pages.cbz").exists()
    folder = Path("season")
    subs = folder / "subs"
    subs.mkdir(parents=True)
    run("ffmpeg", "-v", "error", "-i", "1.mp4", "-f", "lavfi", "-i", "anullsrc=d=4",
        "-map", "0:v", "-map", "1:a", "-map", "1:a", "-c:v", "copy", "-c:a", "aac",
        "-metadata:s:a:0", "language=eng", "-metadata:s:a:1", "language=jpn", "season/01.mkv")
    for lang in ("eng", "rus"):
        (subs / f"01.{lang}.srt").write_text(f"1\n00:00:00,000 --> 00:00:01,000\n{lang}\n\n")
    video = folder / "01.mkv"
    orig = video.read_bytes()
    run("subs", "--dir", "season", "--multi", "--dry-run", "--audio-lang", "jpn")
    assert video.read_bytes() == orig
    run("subs", "--dir", "season", "--multi", "--audio-lang", "jpn")
    info = identify(video)
    assert [t["properties"]["default_track"] for t in info["tracks"][1:]] == [False, True, True, False]
    orig = video.read_bytes()
    run("subs", "-d", "season", "--multi")
    assert video.read_bytes() == orig
    run("subs", "-d", "season", "--remove-subs", "eng")
    assert len(identify(video)["tracks"]) == 4
    run("subs", "-d", "season", "--audio-only", "--audio-lang", "eng")
    assert identify(video)["tracks"][1]["properties"]["default_track"]
    (subs / "01.rus.srt").unlink()
    (subs / "01.ass").write_text("""[Script Info]
ScriptType: v4.00+
[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,18,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,2,10,10,10,1
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:01.00,Default,,0,0,0,,Hello
""")
    fonts = folder / "fonts"
    fonts.mkdir()
    for name in ("Arial.ttf", "Verdana.ttf"):
        shutil.copy(Path("/System/Library/Fonts/Supplemental") / name, fonts)
    run("subs", "-d", "season", "--replace-subs", "--smart-fonts")
    info = identify(video)
    assert len(info["tracks"]) == 4 and info["tracks"][-1]["properties"]["codec_id"] == "S_TEXT/ASS"
    assert [a["file_name"] for a in info["attachments"]] == ["Arial.ttf"]
    orig = video.read_bytes()
    run("subs", "-d", "season", "--smart-fonts")
    assert video.read_bytes() == orig
    run("subs", "-d", "season", "--remove-subs", "all")
    assert not any(t["type"] == "subtitles" for t in identify(video)["tracks"])


with tempfile.TemporaryDirectory() as tmp:
    os.chdir(tmp)
    Path("terminal-notifier").symlink_to("/usr/bin/true")
    os.environ["PATH"] = os.pathsep.join([tmp, str(binaries), os.environ["PATH"]])
    for program in ("subs", "shot"):
        assert (binaries / program).is_file()
        help_text = run(program, "--help")
        assert help_text == run(program, "-h")
        assert "--workers" in help_text and "--parallel" in help_text
        assert all(line.startswith(("  --", "  -h, --help", "  -d, --dir", "  " + program + " ")) for line in help_text.splitlines()[1:])
        run(program, "--parallel", "--workers", "0", fails=True)
        run(program, "ignored.mkv", fails=True)
    run("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i",
        "testsrc2=size=160x120:rate=10:duration=4", "-c:v", "mpeg4", "-g", "30", "1.mp4")
    default_first_test()
    advanced_tests()
    video_tests()
    subs_tests()
    subtitle_defaults_test()
    print("subs, shot: OK")
