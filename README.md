# Компилятор Funny

Лексер, парсер, семантический анализатор, IR/оптимизации и JVM-бэкенд языка Funny
на Go. Нужен **Go 1.27.1 или новее** (см. `go.mod`); для JVM-бэкенда и
интеграционных тестов — **JDK 8+** (`java`, `javac`, `jar`).
Лексер разбивает код на токены, парсер строит дерево программы — AST,
семантический анализатор проверяет имена, типы и инициализацию переменных,
бэкенд генерирует `.class` (версия 49.0 / Java 5) и запускает программу на JVM.

> На macOS Homebrew OpenJDK не добавляется в `PATH` автоматически. Если `java`,
> `javac` или `jar` не находятся (и JVM-интеграционные тесты пропускаются),
> выполните перед сборкой и тестами:
> ```sh
> export PATH=/opt/homebrew/opt/openjdk/bin:$PATH
> ```

[Отчёт по T1 и Финалу: JVM-компилятор](reports/FINAL.md).

[HW3: семантический анализ, типизированный AST и API для HW4](reports/HW3.md).

[HW4: IR, CFG, оптимизации, живость и раскраска](reports/HW4.md).

[HW5: темпоральные спецификации и проверка моделей (Spin)](reports/HW5.md).

[HW6: логика Хоара и слабые предусловия](reports/HW6.md).

## Инструкция

Выполняйте команды из папки `compiler/`.

```sh
# Справка
go run ./cmd/compiler --help

# Разобрать файл и вывести AST в JSON
go run ./cmd/compiler parse example.funny

# Сохранить AST в файл
go run ./cmd/compiler parse example.funny -o ast.json

# Прочитать код из стандартного ввода
go run ./cmd/compiler parse - < example.funny

# Проверить имена, типы и инициализацию; вывести типизированный AST и диагностики
go run ./cmd/compiler check example.funny

# Сохранить результат проверки в файл
go run ./cmd/compiler check example.funny -o check.json

# Проверить код из стандартного ввода
go run ./cmd/compiler check - < example.funny

# Сохранить автомат лексера
go run ./cmd/compiler dfa -o dfa.json

# Запустить тесты
go test ./...

# Получить IR до/после оптимизаций, CFG, граф конфликтов и метрики
go run ./cmd/compiler ir examples/hw4/arithmetic.funny -o /tmp/ir.json

# Отключить оптимизации
go run ./cmd/compiler ir examples/hw4/arithmetic.funny --opt=false

# Собрать рантайм-класс ImmutableIntArray в runtime/funny-runtime.jar
sh runtime/build.sh

# Скомпилировать Funny в .class и запустить вручную на JVM
go run ./cmd/compiler compile examples/fin/arithmetic.funny -o out
java -cp "out:./runtime/funny-runtime.jar" Main

# Скомпилировать и сразу запустить на JVM
go run ./cmd/compiler run examples/fin/arithmetic.funny
go run ./cmd/compiler run examples/step07/growarray.funny --entry grow
go run ./cmd/compiler run file.funny --entry f --args "5, true"
go run ./cmd/compiler run file.funny --runtime-asserts

# Translation validation (бонус): SMT-LIB для пар TAC-блоков до/после оптимизаций
go run ./cmd/compiler validate examples/hw4/arithmetic.funny -o /tmp/tv
go run ./cmd/compiler validate examples/hw4/arithmetic.funny --corrupt -o /tmp/tv-corrupt
sh examples/tv/run.sh
```

Для `compile`/`run` доступны флаги `-o/--out`, `--class`, `--entry`
(по умолчанию `main`), `--args` (значения через запятую: `int`, `true`/`false`),
`--runtime-asserts`, `--opt=true|false`; у `run` также `--classpath` для пути к
`funny-runtime.jar`. При ошибках компиляции выводятся диагностики
`файл:строка:столбец: сообщение`, `.class`-файлы не создаются, код выхода — 1.
Рантайм-исключения JVM (`ArithmeticException`, `ArrayIndexOutOfBoundsException`,
`AssertionError` с `--runtime-asserts`) печатаются стандартным стек-трейсом,
код выхода ненулевой.

Поведение сгенерированного `Main` с позиционными аргументами JVM
(`java Main ...`):

- `0` позиционных аргументов (или `args.length == 0`) — используются значения
  `--args`, зашитые на этапе компиляции;
- неполный набор (`0 < args.length < числа параметров entry`) — в `stderr`
  печатается сообщение `Main: entry <entry> expects N argument(s): <types>; got M`
  и процесс завершается с кодом `2` (без `ArrayIndexOutOfBoundsException`);
- полный или избыточный набор (`args.length >= N`) — разбираются первые `N`
  аргументов, лишние игнорируются; не-`int` значение по-прежнему приводит к
  стандартному `NumberFormatException` JVM.

IR использует `int32`-семантику: переполнение и деление на ноль — наблюдаемые ошибки выполнения, литералы вне диапазона `int32` отклоняются диагностикой. Поддерживается встроенная операция `length` для `int[]` и расширение массива при записи `a[length(a)] = x`.

JVM-ABI: `int` → JVM `int`, `int[]` → `ImmutableIntArray`, несколько скалярных
результатов → `int[]` (порядок `returns`), несколько результатов с массивом →
POJO-класс `<Func>Result`. Подробности, семантика копирования массивов и
расхождения с интерпретатором IR — в [reports/FINAL.md](reports/FINAL.md).

### HW5: проверка моделей (Spin)

Требуется Spin (`brew install spin`). Полный прогон — обе модели (`examples/hw5/protocol.pml`,
`protocol_broken.pml`) × 5 LTL-свойств, трейлы контрпримеров, справедливость `-f` и эксперименты
с опциями (POR / `-DNOREDUCE` / `-DBITSTATE`):

```sh
sh examples/hw5/run.sh        # отчёты прогонов — в examples/hw5/logs/
```

Ручной запуск одного свойства:

```sh
cd examples/hw5
spin -a protocol.pml && cc -O2 -o pan pan.c && ./pan -a -N p5
spin -t -p -g protocol.pml    # разбор контрпримера
```

### HW6: логика Хоара и слабые предусловия

Проверка примеров из [reports/HW6.md](reports/HW6.md): компиляция четырёх программ
Funny, проверка предусловий на входах, запуск эталонного интерпретатора
(включая `assert` в циклах) и проверка постусловий на выходах:

```sh
go run ./examples/hw6/checker   # 33/33 PASS, код выхода 0
```

### Translation validation (бонус)

Команда `validate <file|-> [-o dir] [--corrupt] [--opt=false]` строит IR,
копирует его, применяет `ir.Optimize` (оптимизации `simplify`/`fold`/DCE), а
затем для каждой пары TAC-блоков «до/после» (совпадающие функция и метка)
генерирует SMT-LIB-файл `<func>_<label>.smt2` в каталоге `-o` (по умолчанию
`.`). Кодируются скалярные инструкции `move`, арифметика/сравнения/`bool`
(`+ - * /`, `== != < <= > >=`, `and or ->`, унарные `-`, `not`) в теории `Int`
и `Bool`: входные переменные блока — символические `(declare-const in_... Int)`,
тело — цепочка `(define-fun ...)`, для каждого общего результата добавляется
`(assert (not (= <before> <after>)))`. Ответ Z3 `unsat` означает
эквивалентность; `sat` выводится как контрпример с моделью.

Требуется Z3 (`brew install z3`). Если `z3` нет в `PATH`, команда всё равно
пишет `.smt2`-файлы и печатает команду для ручного запуска. `--corrupt`
намеренно заменяет одно правило `x+0 → x` на `x+0 → x+1`, чтобы получить `sat`
с моделью. `--opt=false` сравнивает идентичную копию IR (проверка самого
конвейера). Флаг `--corrupt` и `--opt=false` удобны для демонстрации.

Ограничения: используется математическая семантика `Int` без переполнения
`int32` (выбранные правила `x+0`, `x*1`, `x*0`, `x-0`, `x-x`, `x/1` и
константное свёртывание int32-безопасны); фрагменты с вызовами, массивами
(`length`/`index`/`update`), `assert`/`assume` и другими неподдерживаемыми
инструкциями пропускаются с пометкой `skipped (unsupported fragment)`.
Массовая проверка:

```sh
sh examples/tv/run.sh   # hw4/arithmetic + fin/arithmetic, fin/control, fin/multireturn; затем --corrupt
```

## Важная информация

### HW2: `parse` и `dfa`

Поведение `parse` сохранено: это синтаксический разбор без семантической проверки.

- Флаг `-o` (или `--out`) задаёт файл для AST. Без него AST выводится в stdout.
- Ошибки выводятся в stderr в формате `файл:строка:столбец: сообщение` и не входят в JSON AST.
- Без ошибок код выхода — `0`. При синтаксических ошибках сохраняется частичный AST, при ошибке лексера дерево не создаётся; код выхода — `1`. При запуске через `go run` также появляется сообщение `exit status 1`.
- Команда `parse` строит автомат сама; запускать `dfa` перед ней не нужно.

### HW3: `check`

- Контракт: `check <file|-> [-o file]`; `--out` — длинная форма `-o`. Без флага JSON выводится в stdout, с флагом — в указанный файл.
- Результат: JSON-объект с полями `ast` (программа или `null`) и `diagnostics` (массив, при успехе `[]`). Диагностики также выводятся в stderr: `файл:строка:столбец: сообщение`; для stdin имя — `<stdin>`.
- При лексической ошибке `ast: null`. При синтаксических ошибках сохраняется частичный AST, семантический анализ не запускается. При семантических ошибках возвращается аннотированный AST с диагностиками.
- Без ошибок код выхода — `0`, при ошибках — `1`; при запуске через `go run` также появляется `exit status 1`. Ошибки чтения/записи и другие служебные сбои не гарантируют JSON-результат.
- `check` использует `ParseForCheck`: общие выражения (включая логические RHS, аргументы и условия) и аннотации `bool`. Команда `parse` остаётся в режиме HW2; она не является заменой `check` для таких программ.
- Подробные правила, ограничения и примеры: [reports/HW3.md](reports/HW3.md).
