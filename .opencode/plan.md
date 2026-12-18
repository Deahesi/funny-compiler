# План: гарантированные 50 баллов (T1 20/20 + Финал 20/20 + бонусы 10/10)

## Цель

Устранить все риски, способные снизить оценку, и добавить третий бонус
(translation validation) для гарантии 10/10 бонусных баллов.

**Критерии приёмки:**

- `go vet ./...` и `go test ./...` проходят с JDK в PATH; JVM-интеграционные
  тесты выполняются (не skip) на машине с JDK.
- Дефект с позиционными JVM-аргументами устранён: `java Main <меньше аргументов,
  чем параметров entry>` печатает понятное сообщение в stderr и завершается с
  кодом 2 (не `ArrayIndexOutOfBoundsException`).
- Translation validation: для 2–3 peephole-правил генерируется SMT-LIB;
  Z3 возвращает `unsat` для корректных правил и `sat` с моделью для намеренно
  испорченного; есть скрипт массовой проверки; тесты идут с Z3 и skip без него.
- README и reports/FINAL.md обновлены: три заявленных бонуса, поведение Main,
  инструкция воспроизводимой проверки (включая PATH для Homebrew OpenJDK).
- Нет регрессий: все существующие тесты и примеры проходят без изменений.

## Решения (подтверждены пользователем)

1. **Третий бонус — translation validation** (не VC/SMT-контракты): дешёвый,
   самодостаточный, не трогает ядро компилятора.
2. **Main при неполном наборе позиционных аргументов** — явная ошибка в stderr
   + `System.exit(2)`. Поведение при `args.length == 0` (зашитые `--args`) и
   `args.length >= params` (разбор всех) не меняется; лишние аргументы
   игнорируются (задокументировать).

## Итоги аудита

| # | Находка | Действие |
| --- | --- | --- |
| 1 | `internal/jvm/mainclass.go:14–31`: при `0 < args.length < len(params)` в сгенерированном Main — недокументированный `ArrayIndexOutOfBoundsException` | Исправить (шаг 1) |
| 2 | Замечание ревьюера «в parseEntryArgs нет проверки»: проверка длины есть (`codegen.go:123–125`), замечание устарело | Только верифицировать при прогоне, код не менять |
| 3 | Ревьюер не смог запустить `go test ./...`: JDK (Homebrew OpenJDK) не в PATH по умолчанию | Шаг 4: задокументировать `export PATH=/opt/homebrew/opt/openjdk/bin:$PATH` в README |
| 4 | Два бонуса могут дать 7–9/10 вместо 10 | Шаги 2–3: третий бонус |
| 5 | Код/тесты/примеры против SPEC: обязательная часть (ABI, ImmutableIntArray, int[]-кортежи, POJO, runtime-исключения, негативные примеры без записи .class, `--opt=false`-эквивалентность, `growarray`) покрыта тестами в `internal/cli/run_test.go`, `internal/jvm/*_test.go` | Дополнить только тестом на исправление #1 и тестами TV |

## Изменяемые/создаваемые файлы

- `internal/jvm/mainclass.go` — исправление #1.
- `internal/cli/run_test.go` — тест #1.
- `internal/tv/` (новый пакет) — SMT-эмиттер + эквивалентность TAC-блоков.
- `internal/tv/tv_test.go` — юнит- и Z3-интеграционные тесты.
- `internal/cli/validate.go` (новый) + регистрация в `internal/cli/root.go`.
- `examples/tv/run.sh` (новый) — массовая проверка; 2–3 демонстрационных
  примера (golden `.smt2` рядом или генерируются скриптом).
- `README.md`, `reports/FINAL.md` — документация.

## Пошаговая реализация

### Шаг 1. Исправление Main: неполный набор позиционных аргументов

`internal/jvm/mainclass.go`, `generateMain`, ветка с `arraylength`:

- После `arraylength` (строка ~15) добавить проверку
  `if_icmpge <len(params)> → ok`, иначе — переход на новую метку `usage`:
  `getstatic System.err` + `println("Main: entry <entry> expects N argument(s): <types>; got M")`
  (строку собрать при генерации, все значения известны статически) +
  `invokestatic System.exit(I)V` (pushInt 2).
- `maxStack` остаётся `16 + 2*len(params)` — достаточно.
- Тест в `internal/cli/run_test.go` (рядом с `TestEntryArgumentsAndClassFlags`):
  entry `main(n: int, flag: bool)`, `runJava(dir, "Main", "7")` → код 2,
  stderr содержит `expects 2 argument`, не содержит
  `ArrayIndexOutOfBoundsException`. Полный набор `runJava(dir,"Main","7","false")`
  → код 0, вывод `7` (уже покрыто — не дублировать).

### Шаг 2. Пакет `internal/tv`: translation validation (бонус)

Архитектура (KISS, без внешних Go-зависимостей):

- **Правила.** Использовать реальный оптимизатор `internal/ir.Optimize`
  (`simplify`: `x+0→x`, `x*1→x`, `x*0→0`, `x-0→x`, `x-x→0`, `x/1→x`;
  `fold` — константное свёртывание). Дополнительно для демонстрации `sat`
  предусмотреть режим `--corrupt`: одно правило намеренно портится
  (`x+0 → x+1`).
- **Кодирование.** SMT-LIB, теория `Int` для скаляров (ограничение задокументировать:
  правила валидируются в математической семантии без переполнения; выбранные
  правила int32-безопасны — у `x+0`, `x*1`, `x-x`, `x/1` нет угловых случаев
  переполнения), `Bool` для `bool`-значений и сравнений.
- **Фрагменты.** Валидировать прямолинейные фрагменты TAC-блоков: инструкции
  `move`/`arith`/`bool`/`compare` с необнуляемыми входами. Блоки/инструкции с
  вызовами, массивами (`length`, `with`, `get`), `assert/assume` — пропускать
  с примечанием `skipped` (фрагмент не поддерживается).
- **Эквивалентность.** Для пары (до, после): входные ref-переменные объявить
  как symbolic (`declare-const x Int`), тело закодировать цепочкой
  `define-fun`/`let`, для каждого общего dest —
  `(assert (not (= <dest_before> <dest_after>)))`;
  `unsat` ⇒ блоки эквивалентны; `sat` ⇒ Z3 выдаёт модель-контрпример.
- **API пакета:** `Emit(before, after *ir.Block, types) (smt string, ok bool)`
  и `Check(files []string) (status, model, error)` — вызов `z3 <file>`
  (`exec.LookPath("z3")`), разбор `unsat`/`sat` + `(model ...)`.

### Шаг 3. CLI `validate` + скрипт + тесты

- `internal/cli/validate.go`: `validate <file|-> [-o dir] [--corrupt] [--opt=false]`.
  Пайплайн: lex→parse→`ir.Generate`→`ir.Clone`→`ir.Optimize`→для каждой функции
  каждой пары блоков (до/после) — `Emit` → запись `<func>_<label>.smt2` в `-o`.
  Если Z3 найден — прогнать каждый файл, печатать `func/label: unsat (equivalent)`
  / `sat (COUNTEREXAMPLE: model)`; код выхода 0 только если все `unsat`.
  Без Z3 — напечатать пути к `.smt2` и сообщение о том, как запустить вручную.
  `--corrupt` применяет испорченное правило — ожидается `sat`.
- `internal/cli/root.go`: зарегистрировать команду.
- `examples/tv/run.sh`: массовая проверка — `validate` на
  `examples/hw4/arithmetic.funny` и 2–3 примерах из `examples/fin/*`
  (конфликтов с JVM-тестами нет: TV не запускает java), затем `--corrupt`
  на одном файле; скрипт проверяет наличие `z3` и заранее сообщает, если его нет.
- Тесты `internal/tv/tv_test.go`:
  - golden: `.smt2` для правила `x+0→x` (симв. вход, `unsat`-ориентированный assert);
  - эквивалентность реальной пары блоков из `examples/hw4/arithmetic.funny`;
  - интеграционный: при наличии `z3` в PATH — `unsat` для корректных, `sat` с
    моделью для `--corrupt`; без `z3` — `t.Skip` с пояснением (как
    `requireJVM`).

### Шаг 4. Документация

- `README.md`:
  - раздел TV: команда `validate`, примеры, требование Z3 (`brew install z3`),
    оговорка о теории Int и пропускаемых фрагментах;
  - поведение Main: 0 позиционных аргументов → зашитые `--args`; неполный набор
    → сообщение + код 2; избыточный — лишние игнорируются; `NumberFormatException`
    для не-`int` значений остаётся стандартным поведением JVM (задокументировать);
  - примечание о JDK: «на macOS Homebrew OpenJDK не в PATH по умолчанию —
    `export PATH=/opt/homebrew/opt/openjdk/bin:$PATH`» (причина, по которой
    внешний проверяющий не смог запустить тесты).
- `reports/FINAL.md`:
  - «Заявленные бонусы»: три пункта — POJO, `--runtime-asserts`,
    translation validation (правила, кодирование, критерий успеха из SPEC:
    `unsat`/`sat`+модель, скрипт);
  - раздел CLI: `validate` + обновлённое поведение позиционных аргументов Main;
  - известные ограничения TV (теория Int, пропуск вызовов/массивов).

### Шаг 5. Финальная валидация (обязательный прогон)

```sh
export PATH=/opt/homebrew/opt/openjdk/bin:$PATH
cd compiler
go vet ./...
go build ./...
sh runtime/build.sh
go test ./...          # все пакеты; JVM-тесты должны идти, а не skip
# smoke:
go run ./cmd/compiler run examples/fin/arithmetic.funny
go run ./cmd/compiler run examples/step07/growarray.funny --entry grow
go run ./cmd/compiler compile examples/fin/arithmetic.funny -o /tmp/fout
java -cp "/tmp/fout:./runtime/funny-runtime.jar" Main 7   # проверка шага 1 вручную при 1 параметре
# TV (если z3 установлен; иначе проверить генерацию .smt2):
go run ./cmd/compiler validate examples/hw4/arithmetic.funny -o /tmp/tv
sh examples/tv/run.sh
```

Проверить вручную: все `examples/fin/*.funny` дают вывод из `.expected`;
`examples/fin/negative/*` не создают `.class` (покрыто тестами — убедиться, что
тесты не skip).

## Риски и граничные случаи

- **Z3 отсутствует у проверяющего** — тесты skip с внятным сообщением, CLI
  печатает готовые `.smt2` + команду запуска; артефакты можно проверить
  вручную. Это допустимо по аналогии с JVM-тестами.
- **Фрагменты с недетерминированными/неподдерживаемыми инструкциями** —
  пропускать с явным `skipped`, не молча.
- **`System.exit(2)` в Main** — не влияет на `run` (пробрасывает код JVM);
  обновить ожидания в документации.
- **Не менять** `internal/ir/execute.go`, ABI, существующие тесты — только
  дополнения.

## Оценка полноты после выполнения

- T1: без изменений, регрессий нет (покрыто прогоном `go test ./...`).
- Финал обязательная часть: 5/5/5/5 подтверждается существующими тестами +
  исправленный дефект #1 (аккуратность CLI/рантайма).
- Бонусы: три реализованных и протестированных (POJO, runtime-asserts,
  translation validation) — «идеальная реализация одного или хорошая двух = 10»,
  с запасом на частичный балл за любой из них.
