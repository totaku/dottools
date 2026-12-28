package main

/*
#include <stdio.h>
static int moveExclusive(const char *from, const char *to) {
 return renamex_np(from, to, RENAME_EXCL);
}
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const journal = ".renamer.json"

type identity struct {
	Device         int64
	Inode          uint64
	Size, Modified int64
}
type change struct {
	From, To string
	ID       identity
}

func lockFolder() (*os.File, error) {
	f, err := os.Open(".")
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("не удалось заблокировать папку: %w", err)
	}
	return f, nil
}

func identify(path string) (identity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return identity{}, err
	}
	if !info.Mode().IsRegular() {
		return identity{}, fmt.Errorf("%q не является обычным файлом", path)
	}
	st := info.Sys().(*syscall.Stat_t)
	return identity{int64(st.Dev), st.Ino, info.Size(), info.ModTime().UnixNano()}, nil
}

func check(plan []change) error {
	if !*undo && len(plan) > 0 {
		if _, err := os.Lstat(journal); !os.IsNotExist(err) {
			if _, err := readJournal(); err != nil {
				return err
			}
		}
	}
	seen := map[string]string{}
	for _, c := range plan {
		key := strings.ToLower(c.To)
		if prev, ok := seen[key]; ok {
			return fmt.Errorf("конфликт имён: %q и %q → %q", prev, c.From, c.To)
		}
		seen[key] = c.From
		if _, err := os.Lstat(c.To); err == nil {
			return fmt.Errorf("имя %q уже занято", c.To)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func safePair(c change) bool {
	folder := filepath.Dir(c.From)
	if folder != "." && folder != "subs" {
		return false
	}
	for _, p := range []string{c.From, c.To} {
		if !validName(filepath.Base(p)) || filepath.Join(folder, filepath.Base(p)) != p {
			return false
		}
	}
	if folder == "subs" {
		info, err := os.Lstat(folder)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return filepath.Ext(c.From) == filepath.Ext(c.To)
}

func readJournal() ([]change, error) {
	if _, err := identify(journal); err != nil {
		return nil, fmt.Errorf("нет доступного журнала %s: %w", journal, err)
	}
	data, err := os.ReadFile(journal)
	if err != nil {
		return nil, err
	}
	var saved []change
	if json.Unmarshal(data, &saved) != nil || len(saved) == 0 {
		return nil, fmt.Errorf("повреждён журнал %s", journal)
	}
	for _, c := range saved {
		if !safePair(c) {
			return nil, fmt.Errorf("недопустимый путь в журнале %s", journal)
		}
	}
	return saved, nil
}

func reversePlan() ([]change, error) {
	saved, err := readJournal()
	if err != nil {
		return nil, err
	}
	var plan []change
	for _, c := range saved {
		id, err := identify(c.To)
		if os.IsNotExist(err) {
			// При прерывании часть файлов может оставаться под исходными именами.
			if before, e := identify(c.From); e == nil && before == c.ID {
				continue
			}
		}
		if err != nil || id != c.ID {
			return nil, fmt.Errorf("отмена невозможна: %q изменён или отсутствует", c.To)
		}
		plan = append(plan, change{c.To, c.From, id})
	}
	return plan, nil
}

func save(plan []change) error {
	f, err := os.CreateTemp(".", ".renamer-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(plan)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), journal)
}

// RENAME_EXCL защищает от появления нового файла между проверкой и переносом.
func move(from, to string, id identity) error {
	if current, err := identify(from); err != nil || current != id {
		return fmt.Errorf("исходный файл %q изменён или отсутствует", from)
	}
	a := append([]byte(from), 0)
	b := append([]byte(to), 0)
	if result, err := C.moveExclusive((*C.char)(unsafe.Pointer(&a[0])), (*C.char)(unsafe.Pointer(&b[0]))); result != 0 {
		return fmt.Errorf("%q → %q: %w", from, to, err)
	}
	return nil
}

func apply(plan []change) error {
	if !*undo && len(plan) > 0 {
		if err := save(plan); err != nil {
			return err
		}
	}
	for i, c := range plan {
		if err := move(c.From, c.To, c.ID); err != nil {
			for j := i - 1; j >= 0; j-- {
				prev := plan[j]
				if rollback := move(prev.To, prev.From, prev.ID); rollback != nil {
					return fmt.Errorf("%w. Ошибка отката: %v. Проверьте --undo --dry-run", err, rollback)
				}
			}
			return err
		}
	}
	if *undo {
		return os.Remove(journal)
	}
	return nil
}
