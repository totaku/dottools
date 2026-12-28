"""Проверка сезона и сохранности оригиналов на временных файлах."""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

binary = Path(sys.argv[1]).resolve() / "mediacheck"


def check(*args, fails=False):
    p = subprocess.run([binary, "-d", folder, *args], text=True, capture_output=True, timeout=30)
    assert p.returncode == int(fails), (args, p)
    assert "\033" not in p.stdout
    return p.stdout


with tempfile.TemporaryDirectory() as work:
    folder = Path(work)
    assert "--deep" in check("--help")
    check(fails=True)
    check("--episodes", "-2", fails=True)
    check("--sub-lang", "ru", fails=True)
    sub = folder / "test.srt"
    sub.write_text("1\n00:00:00,000 --> 00:00:02,000\nHello\n\n")
    first = folder / "Season S01E01.mkv"
    subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=s=160x90:d=1",
                    "-f", "lavfi", "-i", "sine=duration=1", "-i", sub,
                    "-c:v", "mpeg4", "-c:a", "aac", "-c:s", "srt",
                    "-metadata:s:a:0", "language=jpn", "-metadata:s:s:0", "language=rus", first], check=True)
    out = check("--audio-lang", "jpn", "--sub-lang", "rus", "--deep")
    assert "позже видео" in out and "160×90" in out, out
    assert "отсутствует серия 02" in check("--episodes", "2", fails=True).lower()
    assert "нет дорожки" in check("--sub-lang", "eng", fails=True)
    original = first.read_bytes()
    first.write_bytes(original[:len(original) // 2])
    assert "ошибка чтения пакетов" in check(fails=True)
    first.write_bytes(original)
    third = folder / "Season S01E03.mkv"
    shutil.copy(first, third)
    (folder / "Other 03.mp4").write_bytes(b"bad")
    (folder / "04.mkv").symlink_to(first)
    (folder / "Season S02E01.mp4").touch()
    before = {p.name: p.read_bytes() for p in folder.iterdir()}
    assert len(check("--dry-run").splitlines()) == 4
    out = check("--parallel", "--workers", "2", "--full", fails=True)
    for part in ["Отсутствует серия 02", "дубликат по содержимому", "повторяется",
                 "не смог прочитать", "сезон 02"]:
        assert part in out, out
    assert not check("--quiet", fails=True)
    assert before == {p.name: p.read_bytes() for p in folder.iterdir()}

with tempfile.TemporaryDirectory() as work:
    folder = Path(work)
    ass = folder / "sub.ass"
    ass.write_text("""[Script Info]
ScriptType: v4.00+
[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,18,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,2,10,10,10,1
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:00.50,Default,,0,0,0,,Hello
""")
    cmd = ["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=s=160x90:d=1",
           "-i", ass, "-c:v", "mpeg4", "-c:s", "copy"]
    subprocess.run([*cmd, folder / "01.mkv"], check=True)
    assert "не вложены шрифты: arial" in check()
    subprocess.run([*cmd, "-attach", "/System/Library/Fonts/Supplemental/Arial.ttf",
                    "-metadata:s:t", "mimetype=application/x-truetype-font", folder / "02.mkv"], check=True)
    out = check()
    assert out.count("не вложены шрифты") == 1, out
    subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=s=128x72:d=1",
                    "-i", ass, "-map", "0:v", "-map", "1:s", "-map", "1:s",
                    "-disposition:s:0", "default", "-disposition:s:1", "default",
                    "-c:v", "mpeg4", "-c:s", "copy", folder / "03.mkv"], check=True)
    out = check("--full")
    assert "несколько основных дорожек" in out and "128×72" in out and "обычно 160×90" in out, out
print("mediacheck: OK")
