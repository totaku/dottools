// make build
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"flag"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"tools.local/src/internal/cli"
)

const usage = `manga [параметры] [имя тома]
  manga "Берсерк — Том 01"                Собрать том в текущей папке
  manga -d ~/Downloads/Manga "Том 01"     Выбрать папку с главами
  -d, --dir    Папка с главами и готовым томом
  --out-dir ПАПКА  Папка для готовых CBZ
  --version    Версия и дата сборки
  -h, --help   Показать справку
  --series     Собирать серию, включая папки с номерами без слова «Том»
  --exclude N  Пропустить тома по номеру, например --exclude 3,12
  --optimize   InkPad 4 · оттенки серого, до 1404 × 1872 без увеличения
  --split      Делить горизонтальные страницы пополам, правая половина первая
  --crop       Обрезать белые поля
  --dedupe     Оставлять только первое вхождение одинаковых файлов
  --dry-run    Проверить состав и размер тома без записи CBZ

Один аргумент без / задаёт имя тома. Пути с /, а также . и .. задают папку.
Без имени папки «Том 1», «Том 2» дают отдельные CBZ вида «Серия — Том 01.cbz».
Для одного тома по умолчанию используется название папки.
Сначала идут картинки из корня, затем папки с картинками и главы ZIP/CBZ и RAR/CBR.
Сортировка по имени с учётом чисел (1, 2, 10). RAR читается через /usr/bin/tar.
Картинки из корня получают номера 000_0001, 000_0002 и т. д. внутри тома.
Заменяются только тома с меткой manga. При ошибке старый том сохраняется.`

func main() {
	cli.Exit(run(os.Args[1:]))
}

func run(args []string) error {
	flags := flag.NewFlagSet("manga", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() { fmt.Println(usage) }
	var opt options
	version := flags.Bool("version", false, "")
	output := flags.String("out-dir", "", "")
	excluded := make(map[string]bool)
	flags.Func("exclude", "", func(value string) error {
		for _, part := range strings.Split(value, ",") {
			n := strings.TrimSpace(part)
			if !numberFolder.MatchString(n) {
				return fmt.Errorf("укажите номера томов через запятую, например 3,12")
			}
			excluded[volumeNumber(n)] = true
		}
		return nil
	})
	series := flags.Bool("series", false, "")
	flags.BoolVar(&opt.optimize, "optimize", false, "")
	flags.BoolVar(&opt.crop, "crop", false, "")
	flags.BoolVar(&opt.split, "split", false, "")
	flags.BoolVar(&opt.dry, "dry-run", false, "")
	flags.BoolVar(&opt.dedupe, "dedupe", false, "")
	var dir string
	flags.StringVar(&dir, "d", ".", "папка с главами")
	flags.StringVar(&dir, "dir", ".", "папка с главами")
	// Accept switches on either side of the title; keep -d with its value.
	var switches, positionals []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") {
			switches = append(switches, a)
			if (a == "-d" || a == "--dir" || a == "-dir" || a == "--out-dir" || a == "-out-dir" || a == "--exclude" || a == "-exclude") && i+1 < len(args) {
				i++
				switches = append(switches, args[i])
			}
		} else {
			positionals = append(positionals, a)
		}
	}
	if err := flags.Parse(switches); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return fmt.Errorf("%w (справка: manga --help)", err)
	}
	if *version {
		cli.PrintVersion()
		return nil
	}
	args = positionals
	hasDir := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "d" || f.Name == "dir" {
			hasDir = true
		}
	})
	name := ""
	auto := true
	switch {
	case hasDir && len(args) > 1:
		return fmt.Errorf("после папки укажите только имя тома в кавычках")
	case len(args) == 2:
		// Keep the original two-argument interface.
		dir, name = args[0], args[1]
		auto = false
	case len(args) == 1:
		arg := args[0]
		if !hasDir && (strings.Contains(arg, "/") || arg == "." || arg == ".." || arg == "~") {
			dir = arg
		} else {
			name = arg
			auto = false
		}
	case len(args) > 2:
		return fmt.Errorf("слишком много аргументов, заключите имя тома в кавычки")
	}
	if dir == "" {
		return fmt.Errorf("не указана папка с главами")
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(dir, "~"), "/"))
	}
	if auto {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		name = filepath.Base(abs)
		if name == "/" {
			name = "volume"
		}
	}
	if name == "" {
		return fmt.Errorf("пустое имя тома")
	}
	opt.output = dir
	if *output != "" {
		if filepath.IsAbs(*output) {
			opt.output = *output
		} else {
			opt.output = filepath.Join(dir, *output)
		}
		if !auto && filepath.Base(name) != name {
			return fmt.Errorf("с --out-dir укажите имя без пути")
		}
	}
	if auto || *series || len(excluded) > 0 {
		if handled, err := opt.mergeSeries(dir, name, *series, excluded); handled || err != nil {
			return err
		}
	}
	if !strings.EqualFold(filepath.Ext(name), ".cbz") {
		name += ".cbz"
	}
	out := name
	if !filepath.IsAbs(name) {
		out = filepath.Join(opt.output, name)
	}
	return opt.merge(dir, out)
}

// Bare numbers usually name chapters, so only accept them with --series.
var volumeFolder = regexp.MustCompile(`(?i)^(том|vol|volume)[ ._№-]*([0-9]+)$`)
var numberFolder = regexp.MustCompile(`^[0-9]+$`)

func volumeNumber(s string) string {
	n := strings.TrimLeft(s, "0")
	if len(n) < 2 {
		return strings.Repeat("0", 2-len(n)) + n
	}
	return n
}

func (opt options) mergeSeries(dir, title string, explicit bool, excluded map[string]bool) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	type job struct{ folder, number string }
	var jobs []job
	seen := make(map[string]string)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		folder := e.Name()
		number := strings.TrimSpace(folder)
		if match := volumeFolder.FindStringSubmatch(number); match != nil {
			number = match[2]
		} else if !explicit || !numberFolder.MatchString(number) {
			continue
		}
		number = volumeNumber(number)
		if excluded[number] {
			fmt.Printf("Пропускаю «%s» по --exclude\n", folder)
			seen[number] = folder
			continue
		}
		if other, ok := seen[number]; ok {
			return true, fmt.Errorf("у папок «%s» и «%s» один номер тома %s", other, folder, number)
		}
		seen[number] = folder
		jobs = append(jobs, job{folder, number})
	}
	for n := range excluded {
		if _, ok := seen[n]; !ok {
			return true, fmt.Errorf("том %s из --exclude не найден. Для папок без слова «Том» добавьте --series", n)
		}
	}
	if len(jobs) == 0 {
		if len(excluded) > 0 {
			fmt.Println("Все тома исключены.")
			return true, nil
		}
		if explicit {
			return true, fmt.Errorf("нет папок с номерами томов, например «Том 1» или «01»")
		}
		return false, nil
	}
	if filepath.Base(title) != title {
		return true, fmt.Errorf("укажите название серии без пути")
	}
	if strings.EqualFold(filepath.Ext(title), ".cbz") {
		title = title[:len(title)-4]
	}
	sort.Slice(jobs, func(i, j int) bool { return naturalLess(jobs[i].number, jobs[j].number) })
	fmt.Printf("Серия «%s» · Томов: %d\nВ сборку войдут только папки томов.\n", title, len(jobs))
	var failed []string
	for idx, j := range jobs {
		out := filepath.Join(opt.output, fmt.Sprintf("%s — Том %s.cbz", title, j.number))
		fmt.Printf("\n[%02d/%02d] %s → %s\n", idx+1, len(jobs), j.folder, filepath.Base(out))
		if err := opt.merge(filepath.Join(dir, j.folder), out); err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка в папке «%s»: %v\n", j.folder, err)
			failed = append(failed, j.folder)
		}
	}
	if len(failed) > 0 {
		return true, fmt.Errorf("успешно %d из %d, проверьте папки: %s", len(jobs)-len(failed), len(jobs), strings.Join(failed, ", "))
	}
	if opt.dry {
		fmt.Printf("\nПроверено томов: %d\n", len(jobs))
	} else {
		fmt.Printf("\nСобрано томов: %d\n", len(jobs))
	}
	return true, nil
}

func isImage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".bmp", ".gif":
		return true
	}
	return false
}

const marker = "manga.go:volume:v1"

// Compare digit runs by value, without a machine integer size limit.
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for len(a) > 0 && len(b) > 0 {
		if digit(a[0]) && digit(b[0]) {
			i, j := 0, 0
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func visible(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || strings.EqualFold(part, "__MACOSX") {
			return false
		}
	}
	return true
}

func generated(filename string) bool {
	z, err := zip.OpenReader(filename)
	if err != nil {
		return false
	}
	defer z.Close()
	return z.Comment == marker
}

type byteCounter int64

func (c *byteCounter) Write(p []byte) (int, error) { *c += byteCounter(len(p)); return len(p), nil }

func (opt options) merge(dir, out string) error {
	v := volume{options: opt, seen: make(map[[32]byte]string)}
	start := time.Now()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	existing, err := os.Lstat(out)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if existing != nil && (!existing.Mode().IsRegular() || !generated(out)) {
		return fmt.Errorf("%s уже существует без метки manga. Выберите другое имя тома", out)
	}
	var covers, chapters []string
	folders := make(map[string][]page)
	for _, e := range entries {
		name := e.Name()
		if !visible(name) {
			continue
		}
		if e.IsDir() {
			sub := filepath.Join(dir, name)
			files, err := os.ReadDir(sub)
			if err != nil {
				return err
			}
			for _, f := range files {
				if f.Type().IsRegular() && visible(f.Name()) && isImage(f.Name()) {
					filename := filepath.Join(sub, f.Name())
					folders[name] = append(folders[name], page{f.Name(), func() (io.ReadCloser, error) { return os.Open(filename) }})
				}
			}
			if len(folders[name]) > 0 {
				chapters = append(chapters, name)
			}
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		if isImage(name) {
			covers = append(covers, name)
			continue
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".zip", ".cbz", ".cbr", ".rar":
			if !generated(filepath.Join(dir, name)) {
				chapters = append(chapters, name)
			}
		}
	}
	if len(covers)+len(chapters) == 0 {
		if filepath.Clean(dir) == "." {
			return fmt.Errorf("в текущей папке нет картинок или глав")
		}
		return fmt.Errorf("в папке «%s» нет картинок или глав", dir)
	}
	sort.SliceStable(covers, func(i, j int) bool { return naturalLess(covers[i], covers[j]) })
	sort.SliceStable(chapters, func(i, j int) bool { return naturalLess(chapters[i], chapters[j]) })
	var tmp *os.File
	var size byteCounter
	var dst io.Writer = &size
	if opt.dry {
		fmt.Println("Предпросмотр · файл не будет записан")
	} else {
		if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
			return err
		}
		tmp, err = os.CreateTemp(filepath.Dir(out), ".manga-*")
		if err != nil {
			return err
		}
		defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
		dst = io.MultiWriter(tmp, &size)
	}
	z := zip.NewWriter(dst)
	if err := z.SetComment(marker); err != nil {
		return err
	}
	fmt.Printf("📖 %s\n\n", filepath.Base(out))
	if opt.optimize {
		fmt.Println("  PocketBook InkPad 4 · до 1404 × 1872 · оттенки серого")
	}
	coverNum := 0
	for i, name := range covers {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		before := v.total
		err = v.addPage(z, 0, &coverNum, name, f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if before == v.total {
			continue
		}
		label := "Картинка"
		if i == 0 {
			label = "Обложка"
		}
		fmt.Printf("  %-10s %s\n", label, name)
	}
	for i, name := range chapters {
		before := v.total
		n, err := v.addChapter(z, filepath.Join(dir, name), i+1, folders[name])
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if n == 0 {
			return fmt.Errorf("%s: нет страниц", name)
		}
		n = v.total - before
		fmt.Printf("  Глава %02d   %-30s %d стр.\n", i+1, name, n)
	}
	if err := z.Close(); err != nil {
		return err
	}
	summary := fmt.Sprintf("Глав: %d · Страниц: %d · %.2f МБ · %.2f с", len(chapters), v.total, float64(size)/1e6, time.Since(start).Seconds())
	if opt.split || opt.crop || opt.dedupe || opt.optimize {
		fmt.Printf("\n  Исходные картинки: %.2f МБ", float64(v.input)/1e6)
		if v.input > 0 {
			fmt.Printf(" · Изменение размера: %+.1f%%", 100*(float64(size)/float64(v.input)-1))
		}
		fmt.Println()
		if opt.split {
			fmt.Printf("  Разделено разворотов: %d\n", v.spreads)
		}
		if opt.crop {
			fmt.Printf("  Обрезано страниц: %d\n", v.cropped)
		}
		if opt.dedupe {
			fmt.Printf("  Пропущено повторов: %d\n", v.duplicates)
		}
	}
	if opt.dry {
		fmt.Printf("\n  %s\n", summary)
		return nil
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if existing == nil {
		// Link atomically refuses to replace a file created during the merge.
		err = os.Link(tmp.Name(), out)
	} else {
		current, statErr := os.Lstat(out)
		if statErr != nil || !os.SameFile(existing, current) {
			return fmt.Errorf("%s изменился во время сборки", out)
		}
		err = os.Rename(tmp.Name(), out)
	}
	if err != nil {
		return err
	}
	fmt.Printf("\n%s %s\n  %s\n", cli.Color(os.Stdout, "32", "✓"), out, summary)
	return nil
}

func (v *volume) addPage(z *zip.Writer, ch int, num *int, name string, src io.Reader) error {
	ext := strings.ToLower(path.Ext(name))
	emit := func(suffix string, write func(io.Writer) error) error {
		*num++
		method := uint16(zip.Store)
		if suffix == ".bmp" {
			method = zip.Deflate
		}
		dst, err := z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%03d_%04d%s", ch, *num, suffix), Method: method})
		if err != nil {
			return err
		}
		v.total++
		return write(dst)
	}
	if !v.optimize && !v.split && !v.crop && !v.dedupe {
		return emit(ext, func(w io.Writer) error { _, err := io.Copy(w, src); return err })
	}
	data, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	v.input += int64(len(data))
	if v.dedupe {
		key := sha256.Sum256(data)
		at := fmt.Sprintf("%03d/%s", ch, name)
		if first, ok := v.seen[key]; ok {
			fmt.Printf("  Повтор %s совпадает с %s\n", at, first)
			v.duplicates++
			return nil
		}
		v.seen[key] = at
	}
	if !v.optimize && !v.crop && !v.split {
		return emit(ext, func(w io.Writer) error { _, err := w.Write(data); return err })
	}
	return v.transform(data, ext, emit)
}

type page struct {
	name string
	open func() (io.ReadCloser, error)
}

func (v *volume) addChapter(z *zip.Writer, filename string, num int, pages []page) (int, error) {
	if pages == nil {
		r, err := zip.OpenReader(filename)
		if err == zip.ErrFormat {
			spool, err := os.CreateTemp("", "manga-rar-*")
			if err != nil {
				return 0, err
			}
			defer os.Remove(spool.Name())
			defer spool.Close()
			pages, err = readRAR(filename, spool)
			if err != nil {
				return 0, err
			}
		} else if err != nil {
			return 0, err
		} else {
			defer r.Close()
			for _, f := range r.File {
				name := strings.ReplaceAll(f.Name, "\\", "/")
				if f.Mode().IsRegular() && visible(name) && isImage(name) {
					pages = append(pages, page{name, f.Open})
				}
			}
		}
	}
	sort.SliceStable(pages, func(i, j int) bool { return naturalLess(path.Base(pages[i].name), path.Base(pages[j].name)) })
	seq := 0
	for _, p := range pages {
		src, err := p.open()
		if err != nil {
			return 0, err
		}
		err = v.addPage(z, num, &seq, p.name, src)
		src.Close()
		if err != nil {
			return 0, fmt.Errorf("%s: %w", p.name, err)
		}
	}
	return len(pages), nil
}

// macOS bsdtar converts RAR to a sequential tar stream. Keep one chapter
// in a scratch file for sorting, never extract paths supplied by the archive.
func readRAR(filename string, spool *os.File) ([]page, error) {
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	checks, err := rarChecks(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/usr/bin/tar", "-cf", "-", "@"+filename)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pages, readErr := spoolPages(tar.NewReader(pipe), spool, checks)
	if readErr == nil {
		_, readErr = io.Copy(io.Discard, pipe)
	}
	pipe.Close()
	err = cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if err != nil {
		return nil, fmt.Errorf("не удалось прочитать RAR (%v) %s", err, strings.TrimSpace(stderr.String()))
	}
	return pages, nil
}

func spoolPages(tr *tar.Reader, spool *os.File, checks []rarCheck) ([]page, error) {
	var pages []page
	var offset int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			if len(checks) != 0 {
				return nil, fmt.Errorf("RAR прочитан не полностью")
			}
			return pages, nil
		}
		if err != nil {
			return nil, err
		}
		name := strings.ReplaceAll(h.Name, "\\", "/")
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if len(checks) == 0 || !h.FileInfo().Mode().IsRegular() {
			return nil, fmt.Errorf("неподдерживаемая запись RAR %s", name)
		}
		check := checks[0]
		checks = checks[1:]
		sum := crc32.NewIEEE()
		src := io.TeeReader(tr, sum)
		keep := visible(name) && isImage(name)
		var dst io.Writer = spool
		if !keep {
			dst = io.Discard
		}
		n, err := io.Copy(dst, src)
		if err != nil {
			return nil, err
		}
		if check.present && sum.Sum32() != check.crc {
			return nil, fmt.Errorf("%s: ошибка CRC32", name)
		}
		if !keep {
			continue
		}

		start := offset
		pages = append(pages, page{name, func() (io.ReadCloser, error) { return io.NopCloser(io.NewSectionReader(spool, start, n)), nil }})
		offset += n
	}
}

// bsdtar can return success on corrupt stored RAR data. Read the per-file
// CRCs in archive order, leaving decompression to macOS.
type rarCheck struct {
	crc     uint32
	present bool
}

var invalidRAR = fmt.Errorf("повреждённый или неподдерживаемый архив RAR")

func rarChecks(f *os.File) ([]rarCheck, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	var sig [7]byte
	if _, err = io.ReadFull(f, sig[:]); err != nil || string(sig[:6]) != "Rar!\x1a\x07" || sig[6] > 1 {
		return nil, fmt.Errorf("повреждённый архив или неизвестный формат")
	}
	r5 := sig[6] == 1
	if r5 {
		var end [1]byte
		if _, err = io.ReadFull(f, end[:]); err != nil || end[0] != 0 {
			return nil, invalidRAR
		}
	}
	var checks []rarCheck
	for {
		var size uint64
		var check *rarCheck
		var last bool
		if r5 {
			size, check, last, err = rar5Block(f)
		} else {
			size, check, last, err = rar4Block(f)
		}
		if err != nil {
			return nil, err
		}
		if last {
			return checks, nil
		}
		if check != nil {
			checks = append(checks, *check)
		}
		pos, err := f.Seek(0, io.SeekCurrent)
		if err != nil || size > uint64(info.Size()-pos) {
			return nil, invalidRAR
		}
		if _, err = f.Seek(int64(size), io.SeekCurrent); err != nil {
			return nil, err
		}
	}
}

func rar4Block(f *os.File) (uint64, *rarCheck, bool, error) {
	var prefix [7]byte
	if _, err := io.ReadFull(f, prefix[:]); err != nil {
		return 0, nil, false, invalidRAR
	}
	le := binary.LittleEndian
	flags := le.Uint16(prefix[3:])
	length := int(le.Uint16(prefix[5:]))
	if length < 7 {
		return 0, nil, false, invalidRAR
	}
	h := make([]byte, length)
	copy(h, prefix[:])
	if _, err := io.ReadFull(f, h[7:]); err != nil || uint16(crc32.ChecksumIEEE(h[2:])) != le.Uint16(h) {
		return 0, nil, false, invalidRAR
	}
	var size uint64
	if flags&0x8000 != 0 || h[2] == 0x74 {
		if length < 11 {
			return 0, nil, false, invalidRAR
		}
		size = uint64(le.Uint32(h[7:]))
	}
	if h[2] != 0x74 {
		return size, nil, h[2] == 0x7b, nil
	}
	if length < 32 || flags&7 != 0 {
		return 0, nil, false, invalidRAR
	}
	if flags&0x100 != 0 {
		if length < 40 {
			return 0, nil, false, invalidRAR
		}
		size += uint64(le.Uint32(h[32:])) << 32
	}
	if flags&0xe0 == 0xe0 {
		return size, nil, false, nil
	}
	return size, &rarCheck{le.Uint32(h[16:]), true}, false, nil
}

func rar5Block(f *os.File) (uint64, *rarCheck, bool, error) {
	var prefix [7]byte
	if _, err := io.ReadFull(f, prefix[:]); err != nil {
		return 0, nil, false, invalidRAR
	}
	length, n := binary.Uvarint(prefix[4:])
	if n <= 0 || length < 3 || length > 2<<20 {
		return 0, nil, false, invalidRAR
	}
	h := make([]byte, n+int(length))
	copy(h, prefix[4:])
	le := binary.LittleEndian
	if _, err := io.ReadFull(f, h[3:]); err != nil || crc32.ChecksumIEEE(h) != le.Uint32(prefix[:]) {
		return 0, nil, false, invalidRAR
	}
	r := bytes.NewReader(h[n:])
	var err error
	next := func() uint64 {
		if err != nil {
			return 0
		}
		var v uint64
		v, err = binary.ReadUvarint(r)
		return v
	}
	kind, flags := next(), next()
	if flags&1 != 0 {
		next()
	} // extra area size
	var size uint64
	if flags&2 != 0 {
		size = next()
	}
	if err != nil || flags&0x18 != 0 || kind == 4 {
		return 0, nil, false, invalidRAR
	}
	if kind != 2 {
		return size, nil, kind == 5, nil
	}
	fileFlags := next()
	next() // unpacked size
	next() // attributes
	if err != nil {
		return 0, nil, false, invalidRAR
	}
	if fileFlags&1 != 0 {
		return size, nil, false, nil
	}
	if fileFlags&2 != 0 {
		r.Seek(4, io.SeekCurrent)
	}
	c := &rarCheck{present: fileFlags&4 != 0}
	if c.present {
		if err := binary.Read(r, le, &c.crc); err != nil {
			return 0, nil, false, invalidRAR
		}
	}
	return size, c, false, nil
}
