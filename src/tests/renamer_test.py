"""Проверки переименования и отмены на временных файлах."""
from pathlib import Path
import subprocess
import sys
import tempfile

binary = Path(sys.argv[1]).resolve() / "renamer"


def run(*args, fails=False):
    result = subprocess.run([binary, "-d", root, *args], text=True,
                            capture_output=True, timeout=10)
    assert result.returncode == int(fails), (args, result)
    return result.stderr if fails else result.stdout


with tempfile.TemporaryDirectory() as work:
    root = Path(work)
    assert "--template" in run("-h")
    assert "renamer" in run("--version")
    run(fails=True)
    run("--title", "../x", fails=True)
    run("--title", "x", "--template", "{chapter}", fails=True)
    run("--undo", "--title", "x", fails=True)
    (root / "subs").mkdir()
    stem = "[SubsPlease] Frieren - 01 (1080p) [A7F31B22]"
    pairs = {
        "01.ass": "Frieren - S01E01.ass",
        stem + ".mkv": "Frieren - S01E01.mkv",
        stem + ".rus.ass": "Frieren - S01E01.rus.ass",
        "subs/" + stem + ".en.forced.SRT": "subs/Frieren - S01E01.en.forced.SRT",
        "show.S02E03.1080p.MP4": "Frieren - S02E03.MP4",
    }
    for name in pairs:
        (root / name).write_text(name)
    (root / "trailer.mkv").touch()
    (root / "04.mkv").symlink_to("trailer.mkv")
    args = ["--title", "Frieren", "--season", "1"]
    before = set(root.rglob("*"))
    output = run(*args, "--dry-run", "--full")
    assert "trailer.mkv" in output and "01.ass" in output
    assert before == set(root.rglob("*"))
    for old, new in pairs.items():
        assert f"{old} → {new}" in output
    assert not run(*args, "--quiet")
    assert "Нет файлов" in run(*args)
    for old, new in pairs.items():
        assert (root / new).read_text() == old
    assert not (root / "Frieren - S01E04.mkv").exists()
    assert "5" in run("--undo", "--dry-run")
    taken = root / (stem + ".mkv")
    taken.write_text("другой файл")
    run("--undo", fails=True)
    assert taken.read_text() == "другой файл"
    taken.unlink()
    run("--undo")
    assert before == set(root.rglob("*"))
    (root / "01.mkv").touch()
    assert "конфликт" in run(*args, fails=True)
    assert not (root / ".renamer.json").exists()
    (root / "01.mkv").unlink()
    run(*args)
    (root / "Frieren - S02E03.MP4").write_text("замена")
    run("--undo", fails=True)
    assert not taken.exists()

with tempfile.TemporaryDirectory() as work:
    root = Path(work)
    (root / "Ch. 7.5.cbz").touch()
    (root / "Vol. 2.zip").touch()
    run("--title", "Манга", "--mode", "chapter", "--template", "{title} {chapter}")
    assert (root / "Манга 007.5.cbz").exists()
    run("--undo")
    run("--title", "Манга", "--mode", "volume")
    assert (root / "Манга - Том 02.zip").exists()
    assert (root / "Ch. 7.5.cbz").exists()

with tempfile.TemporaryDirectory() as work:
    root = Path(work)
    (root / "subs").mkdir()
    args = ["--title", "Frieren"]
    sources = ["Show S01E01.mkv", "Show S02E01.mkv", "Show S02E02.mkv",
               "subs/01.ass", "subs/Фрирен - 2.rus.forced.SRT", "subs/Перевод S02E01.eng.ass",
               "subs/S03E02.ass", "subs/03.ass", "subs/Show S01E01.ass"]
    for name in sources:
        (root / name).write_text(name)
    out = run(*args, "--dry-run")
    assert "Пропуск subs/01.ass" in out and "несколько видео" in out
    run(*args)
    for name in ["subs/01.ass", "subs/S03E02.ass", "subs/03.ass"]:
        assert (root / name).read_text() == name
    assert (root / "subs/Frieren - S02E02.rus.forced.SRT").read_text() == sources[4]
    assert (root / "subs/Frieren - S02E01.eng.ass").read_text() == sources[5]
    assert (root / "subs/Frieren - S01E01.ass").read_text() == sources[8]
    run("--undo")
    assert all((root / name).read_text() == name for name in sources)
    run(*args, "--season", "2")
    assert (root / "subs/Frieren - S02E01.ass").read_text() == "subs/01.ass"
    run("--undo")
    (root / "subs/Другая версия S02E01.ass").touch()
    assert "конфликт" in run(*args, "--season", "2", fails=True)
    assert all((root / name).read_text() == name for name in sources)
