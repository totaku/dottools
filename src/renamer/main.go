package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"tools.local/src/internal/cli"
)

var (
	flags   = flag.NewFlagSet("renamer", flag.ExitOnError)
	title   = flags.String("title", "", "Название сериала или манги")
	season  = flags.Int("season", 1, "Сезон для серий без указания сезона")
	mode    = flags.String("mode", "episode", "Режим нумерации")
	pattern = flags.String("template", "", "Шаблон имени")
	undo    = flags.Bool("undo", false, "Вернуть прежние имена")
	version = flags.Bool("version", false, "Версия и дата сборки")
	dir     = flags.String("dir", ".", "Рабочая папка")
)

func main() {
	flags.StringVar(dir, "d", ".", "Рабочая папка")
	for _, key := range []string{"dry-run", "full", "quiet"} {
		f := flag.Lookup(key)
		flags.Var(f.Value, key, f.Usage)
	}
	flags.Usage = func() {
		fmt.Print(`renamer --title "Frieren" --season 1 --dry-run
renamer --title "Берсерк" --mode chapter
renamer --undo

  -d, --dir ПАПКА     Рабочая папка (по умолчанию текущая)
  --title НАЗВАНИЕ    Название сериала или манги
  --mode РЕЖИМ        episode (по умолчанию), chapter или volume
  --season N          Сезон для серий без явного номера сезона (по умолчанию 1)
  --template ШАБЛОН   Имя без расширения. Поля {title}, {season}, {episode},
                      {chapter} или {volume} в зависимости от режима
  --dry-run           Проверить план без записи
  --undo              Отменить последнее переименование в папке
  --full              Показать также пропущенные файлы
  --quiet             Только ошибки
  --version           Версия и дата сборки
  -h, --help          Показать справку
`)
	}
	flags.Parse(os.Args[1:])
	if *version {
		cli.PrintVersion()
		return
	}
	cli.Exit(run())
}

func run() error {
	if flags.NArg() != 0 {
		return fmt.Errorf("для выбора папки используйте --dir")
	}
	if err := os.Chdir(*dir); err != nil {
		return err
	}
	lock, err := lockFolder()
	if err != nil {
		return err
	}
	defer lock.Close()
	var plan []change
	if *undo {
		if specified("title", "season", "mode", "template") {
			return fmt.Errorf("--undo нельзя сочетать с параметрами имени")
		}
		plan, err = reversePlan()
	} else {
		*title = strings.TrimSpace(*title)
		plan, err = makePlan()
	}
	if err != nil {
		return err
	}
	if err = check(plan); err != nil {
		return err
	}
	if !*cli.Dry {
		if err = apply(plan); err != nil {
			return err
		}
	}
	if !*cli.Quiet {
		for _, c := range plan {
			fmt.Printf("%s → %s\n", c.From, c.To)
		}
		switch {
		case *cli.Dry:
			fmt.Printf("К переименованию файлов: %d\n", len(plan))
		case len(plan) == 0:
			fmt.Println("Нет файлов для переименования")
		default:
			fmt.Printf("Переименовано файлов: %d\n", len(plan))
		}
	}
	return nil
}

func specified(names ...string) bool {
	found := false
	flags.Visit(func(f *flag.Flag) {
		for _, name := range names {
			if f.Name == name {
				found = true
			}
		}
	})
	return found
}
