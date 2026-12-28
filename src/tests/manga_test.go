// Запуск из корня: make -C src test
package main

import (
	"archive/zip"
	"bytes"
	"encoding/hex"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestDefaultDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	t.Chdir(dir)
	must(t, os.WriteFile("cover.jpg", []byte("cover"), 0600))
	must(t, run(nil))
	_, err := os.Stat(filepath.Base(dir) + ".cbz")
	must(t, err)
}

func TestVolume(t *testing.T) {
	dir := t.TempDir()
	file := func(s string) string { return filepath.Join(dir, s) }
	write := func(name string, b []byte) { must(t, os.WriteFile(file(name), b, 0600)) }
	read := func(name string) []byte { b, err := os.ReadFile(file(name)); must(t, err); return b }
	write("00_cover.jpg", []byte("cover"))
	write("._cover.jpg", []byte("ignore"))
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, data := range map[string]string{"sub/10.JPG": "1b", "2.jpg": "1a", "__MACOSX/1.jpg": "junk", "._3.jpg": "junk"} {
		dst, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		must(t, err)
		_, err = io.WriteString(dst, data)
		must(t, err)
	}
	must(t, w.Close())
	write("1.cbz", buf.Bytes())
	// Tiny RAR4 and RAR5 fixtures containing stored pages with CRC32.
	for name, data := range map[string]string{
		"2.cbr":  "526172211a0700cf907300000d00000000000000839d7400802600020000000200000003fa46150ff01514491d300600a481000031302e6a7067326273bc740080250002000000020000000340171c96f01514491d300500a4810000322e6a70673261c43d7b00400700",
		"10.rar": "526172211a070100c51a333203010000db19ac2b1202020304032088311b3f000005332e706e673130611d77565103050400",
	} {
		b, err := hex.DecodeString(data)
		must(t, err)
		write(name, b)
	}
	for _, name := range []string{"vol.cbz", "vol.cbz", "other.cbz"} {
		must(t, (options{}).merge(dir, file(name)))
		r, err := zip.OpenReader(file(name))
		must(t, err)
		want := []string{"cover", "1a", "1b", "2a", "2b", "10a"}
		if len(r.File) != len(want) || r.File[0].Name != "000_0001.jpg" {
			t.Fatal("unexpected volume layout")
		}
		for i, p := range r.File {
			f, err := p.Open()
			must(t, err)
			b, err := io.ReadAll(f)
			must(t, err)
			must(t, f.Close())
			if string(b) != want[i] {
				t.Fatalf("%s: %q, want %s", p.Name, b, want[i])
			}
		}
		must(t, r.Close())
	}
	if (options{}).merge(dir, file("1.cbz")) == nil || !bytes.Equal(read("1.cbz"), buf.Bytes()) {
		t.Fatal("source overwritten")
	}
	old := read("vol.cbz")
	for _, bad := range [][]byte{[]byte("junk"), bytes.ReplaceAll(read("10.rar"), []byte("10a"), []byte("xxx")), bytes.ReplaceAll(read("2.cbr"), []byte("2b"), []byte("xx")), bytes.ReplaceAll(buf.Bytes(), []byte("1a"), []byte("xx"))} {
		write("4.cbz", bad)
		if (options{}).merge(dir, file("vol.cbz")) == nil || !bytes.Equal(read("vol.cbz"), old) {
			t.Fatal("corruption did not abort merge")
		}
	}
}

func TestVolumeArguments(t *testing.T) {
	t.Chdir(t.TempDir())
	must(t, os.Mkdir("Manga", 0700))
	must(t, os.WriteFile("cover.jpg", []byte("here"), 0600))
	must(t, os.WriteFile("Manga/cover.jpg", []byte("there"), 0600))
	for _, tc := range []struct {
		args      []string
		out, want string
	}{
		{[]string{"Берсерк — Том 01"}, "Берсерк — Том 01.cbz", "here"},
		{[]string{"Manga"}, "Manga.cbz", "here"},
		{[]string{"-d", "Manga"}, "Manga/Manga.cbz", "there"},
		{[]string{"--dir", "Manga", "Vol.cbz"}, "Manga/Vol.cbz", "there"},
		{[]string{".", "Old"}, "Old.cbz", "here"},
		{[]string{"Manga", "Old"}, "Manga/Old.cbz", "there"},
		{[]string{"./Manga"}, "Manga/Manga.cbz", "there"},
	} {
		must(t, run(tc.args))
		z, err := zip.OpenReader(tc.out)
		must(t, err)
		f, err := z.Open("000_0001.jpg")
		must(t, err)
		data, err := io.ReadAll(f)
		must(t, err)
		must(t, f.Close())
		must(t, z.Close())
		if string(data) != tc.want {
			t.Fatalf("%v: wrong folder", tc.args)
		}
		must(t, os.Remove(tc.out))
	}
}

func TestInkPad(t *testing.T) {
	t.Chdir(t.TempDir())
	must(t, os.Mkdir("Chapter 2", 0700))
	spread := image.NewRGBA(image.Rect(0, 0, 201, 140))
	draw.Draw(spread, spread.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(spread, image.Rect(10, 12, 90, 108), image.Black, image.Point{}, draw.Src)
	draw.Draw(spread, image.Rect(111, 20, 180, 90), image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
	var data bytes.Buffer
	must(t, png.Encode(&data, spread))
	must(t, os.WriteFile("Chapter 2/1.png", data.Bytes(), 0600))
	must(t, os.WriteFile("Chapter 2/2.png", data.Bytes(), 0600))
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	w, err := z.Create("3.jpg")
	must(t, err)
	must(t, jpeg.Encode(w, image.NewGray(image.Rect(0, 0, 1800, 2400)), nil))
	must(t, z.Close())
	must(t, os.WriteFile("Chapter 10.cbz", archive.Bytes(), 0600))
	args := []string{"--split", "Test", "--crop", "--dedupe", "--optimize"}
	must(t, run(append(args, "--dry-run")))
	if _, err = os.Stat("Test.cbz"); !os.IsNotExist(err) {
		t.Fatal("dry run wrote a file")
	}
	must(t, run(args))
	read := func(name string) []image.Image {
		r, err := zip.OpenReader(name)
		must(t, err)
		defer r.Close()
		var pages []image.Image
		for _, p := range r.File {
			f, err := p.Open()
			must(t, err)
			img, _, err := image.Decode(f)
			must(t, err)
			must(t, f.Close())
			pages = append(pages, img)
		}
		return pages
	}
	pages := read("Test.cbz")
	if len(pages) != 3 {
		t.Fatal(len(pages))
	}
	for i, size := range []image.Point{{77, 78}, {88, 104}, {1404, 1872}} {
		if pages[i].Bounds().Size() != size || pages[i].ColorModel() != color.GrayModel {
			t.Errorf("page %d: %T %v", i, pages[i], pages[i].Bounds())
		}
	}
	if y, _, _, _ := pages[0].At(12, 12).RGBA(); y == 0 || y == 65535 {
		t.Fatal("right side missing")
	}
	must(t, run([]string{"--split", "Color"}))
	pages = read("Color.cbz")
	if len(pages) != 5 || pages[0].Bounds().Dx() != 101 || pages[1].Bounds().Dx() != 100 {
		t.Fatal("odd width split")
	}
	if r, g, _, _ := pages[0].At(20, 24).RGBA(); r != 65535 || g != 0 {
		t.Fatal("unexpected orientation or color")
	}
	must(t, run([]string{"--crop", "Crop"}))
	pages = read("Crop.cbz")
	if pages[0].Bounds().Size() != image.Pt(178, 104) {
		t.Fatal("crop")
	}
}

func TestSeries(t *testing.T) {
	t.Chdir(t.TempDir())
	must(t, os.Mkdir("Fool Night", 0700))
	t.Chdir("Fool Night")
	for _, folder := range []string{"том 1", "Том 02", "Vol. 10", "3"} {
		must(t, os.Mkdir(folder, 0700))
		must(t, os.WriteFile(filepath.Join(folder, "cover.jpg"), []byte("common"), 0600))
		must(t, os.Mkdir(filepath.Join(folder, "Chapter 1"), 0700))
		must(t, os.WriteFile(filepath.Join(folder, "Chapter 1", "01.jpg"), []byte(folder), 0600))
	}
	must(t, run([]string{"--dry-run"}))
	matches, err := filepath.Glob("*.cbz")
	must(t, err)
	if len(matches) != 0 {
		t.Fatal(matches)
	}
	must(t, run(nil))
	must(t, run([]string{"--dedupe"}))
	matches, err = filepath.Glob("*.cbz")
	must(t, err)
	if len(matches) != 3 {
		t.Fatal(matches)
	}
	for num, folder := range map[string]string{"01": "том 1", "02": "Том 02", "10": "Vol. 10"} {
		z, err := zip.OpenReader("Fool Night — Том " + num + ".cbz")
		must(t, err)
		if len(z.File) != 2 {
			t.Fatal(folder)
		}
		f, err := z.Open("001_0001.jpg")
		must(t, err)
		data, err := io.ReadAll(f)
		must(t, err)
		must(t, f.Close())
		must(t, z.Close())
		if string(data) != folder {
			t.Fatal(string(data))
		}
	}
	must(t, run([]string{"--series", "Other"}))
	_, err = os.Stat("Other — Том 03.cbz")
	must(t, err)
	must(t, os.Mkdir("Том 001", 0700))
	if run([]string{"--series", "Conflict"}) == nil {
		t.Fatal("duplicate volume")
	}
	matches, err = filepath.Glob("Conflict*.cbz")
	must(t, err)
	if len(matches) > 0 {
		t.Fatal(matches)
	}
}

func TestExclude(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, folder := range []string{"Том 01", "том 2", "Vol. 3", "04"} {
		must(t, os.Mkdir(folder, 0700))
	}
	must(t, os.WriteFile("том 2/cover.jpg", []byte("ok"), 0600))
	must(t, os.WriteFile("Vol. 3/broken.zip", []byte("bad"), 0600))
	must(t, os.WriteFile("Book — Том 01.cbz", []byte("old"), 0600))
	must(t, run([]string{"--series", "Book", "--exclude", "1,03", "--exclude=4"}))
	data, err := os.ReadFile("Book — Том 01.cbz")
	must(t, err)
	if string(data) != "old" || !generated("Book — Том 02.cbz") {
		t.Fatal("unexpected volume selection")
	}
	must(t, run([]string{"--exclude", "01,2,3"}))
	for _, arg := range []string{"2,", "bad", "99"} {
		if run([]string{"--exclude", arg}) == nil {
			t.Fatal(arg)
		}
	}
	matches, err := filepath.Glob("*.cbz")
	must(t, err)
	if len(matches) != 2 {
		t.Fatal(matches)
	}
}
