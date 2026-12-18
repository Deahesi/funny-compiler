# Отчёт по T1 и Финалу: компилятор Funny для JVM

Основание: [tasks/SPEC.md](../tasks/SPEC.md). Реализованные части: семантическая
проверка запрета записи в параметры, JVM-кодогенерация (собственный class-writer
на Go, версия class-файла 49.0 / Java 5, без внешних зависимостей), рантайм
`ImmutableIntArray`, CLI-команды `compile`/`run`, примеры и тесты.

## Маппинг типов и ABI

| Funny | JVM |
| --- | --- |
| `int` | `I` |
| `bool` | `Z` в дескрипторах; внутри метода — `int` 0/1 |
| `int[]` | `LImmutableIntArray;` |
| функция/формула | `public static` метод в одном `public final` классе модуля; имя метода = имя функции |
| 0 результатов | `()V` (нет результатов) |
| 1 скалярный результат | возвращаемый тип `I`/`Z`, `ireturn` |
| 1 массив | `LImmutableIntArray;`, `areturn` |
| ≥2 результатов, все скалярные | `int[]` (`[I`) фиксированной длины; `bool` → 0/1; порядок = порядок `returns` |
| ≥2 результатов, есть массив | `L<Func>Result;` — сгенерированный POJO-класс (бонус-вариант ABI) |

Имя класса модуля берётся из флага `--class` либо из санитизированного базового
имени файла (например, `calls-arrays.funny` → `calls_arrays`); для stdin —
`Module`. Коллизия с `Main`, `ImmutableIntArray` или именем POJO-класса
отклоняется диагностикой компиляции.

Генерируются классы:

- `<Class>.class` — модуль со всеми функциями и формулами (все методы `public static`);
- `<Func>Result.class` — для функций с несколькими результатами, среди которых есть `int[]`;
- `Main.class` — точка входа `public static void main(String[] args)`.

Формулы (`p(x) => ...`) компилируются в статические методы с результатом `bool`.
Вызовы — `invokestatic` в класс модуля; для рекурсии это прямой `invokestatic`.

## Копирование массивов и семантика обновлений

Массивы в языке — значения, а не изменяемые ссылки. Рантайм-класс
[`runtime/ImmutableIntArray.java`](../runtime/ImmutableIntArray.java) содержит
`private final int[] data`, методы `length()`, `get(int)`, `with(int,int)`,
фабрики `of(int...)`, `copyOf(int[])`; класс находится в default-пакете.

- Чтение `a[i]` → `invokevirtual ImmutableIntArray.get(I)I`; при
  `i < 0 || i >= length` класс бросает `ArrayIndexOutOfBoundsException`.
- Запись `a[i] = v` после обессахаривания в `ArrayUpdate` → `with(I,I)LImmutableIntArray;`.
  `with` создаёт новый экземпляр длины `max(length(), i + 1)`, сохраняет прежние
  элементы и заполняет пропущенные позиции нулями; отрицательный индекс бросает
  `ArrayIndexOutOfBoundsException` из `ImmutableIntArray.with`.
- `length(a)` имеет приоритет пользовательская функция `length`, иначе
  `invokevirtual ImmutableIntArray.length()I`.
- Копирование `b = a` — копирование ссылки на неизменяемое значение; последующее
  `b[i] = v` заменяет переменную `b` новым массивом и не меняет `a`.
- В начале каждого вызова все локальные и возвращаемые переменные типа `int[]`
  (включая выведенные типы) инициализируются пустым массивом:
  `iconst_0; newarray int; invokestatic ImmutableIntArray.of([I)LImmutableIntArray;`.
  Параметры-массивы не перезаписываются — они получают значения вызывающей стороны.
  Семантическая проверка также считает локальные/возвращаемые `int[]`
  инициализированными пустым массивом на входе, поэтому запись в пустой массив
  (`out[0] = 42`) допустима и создаёт [`[42]`](../examples/step07/growarray.funny).

Пример `examples/step07/growarray.funny`:

```funny
grow() returns first: int[], grown: int[] {
    first[0] = 42;
    grown[0] = 42;
    grown[3] = 17;
}
```

Вывод при `--entry grow`: `[42]` и `[42, 0, 0, 17]` (функция возвращает два
массива через POJO `growResult`, `Main` печатает каждый результат на отдельной строке).

## Многозначный возврат

Обязательная схема SPEC — `int[]` фиксированной длины для нескольких скалярных
результатов: `bool` упаковывается как 0/1, порядок элементов совпадает с порядком
`returns`. На стороне возврата генерируется `newarray int` + `iastore`, на стороне
вызова — `iaload` по индексу результата.

Для кортежей, содержащих `int[]`, реализован бонус-вариант ABI: POJO-класс
`<Func>Result` с `public final` полями `r0, r1, ...`, конструктором со всеми
результатами и распаковкой через `getfield`. Например, `update(...) returns out: int[], flag: bool`
возвращает `updateResult` с полями `r0: LImmutableIntArray;` и `r1: Z`.

## Стратегия проверок

**Компилятор (статические проверки с позициями `файл:строка:столбец`):**

- лексер/парсер и семантические проверки имён, типов, арности вызовов и кортежей,
  инициализации (HW2/HW3);
- запрет записи в параметры, включая `x = ...` для скалярного параметра и
  `a[i] = ...` для параметра-массива (`cannot assign to parameter "..."`);
  копия `out = a; out[i] = v` разрешена;
- проверка существования точки входа, аргументов `--args`, коллизий имён классов;
- при ошибках компиляции `.class`-файлы не создаются, код выхода — 1.

**Рантайм (JVM):**

- деление на ноль → `java.lang.ArithmeticException` (инструкция `idiv`);
- чтение за границей массива → `ArrayIndexOutOfBoundsException` из `ImmutableIntArray.get`;
- запись по отрицательному индексу → `ArrayIndexOutOfBoundsException` из
  `ImmutableIntArray.with`;
- `assert`/`assume` без флага: предикат вычисляется и результат отбрасывается
  (`pop`), поэтому возможные исключения в предикате остаются наблюдаемыми;
- `--runtime-asserts`: для `assert` и `assume` вставляется проверка; при значении 0
  бросается `java.lang.AssertionError` (`new AssertionError; dup; invokespecial <init>;
  athrow`). Проверяются оба вида инструкций (документировано как решение реализации).

**Известные расхождения с эталонным интерпретатором IR:**

- `int32`-переполнение: JVM `iadd/isub/imul` молча заворачивает по модулю 2^32;
  `idiv(MinInt32, -1)` даёт `MinInt32` без исключения. Интерпретатор HW4 считает
  переполнение наблюдаемой ошибкой. Тесты эквивалентности используют подмножество
  без переполнений.
- Запись `a[i]` при `i > length(a)`: JVM-цель следует SPEC — `ImmutableIntArray.with`
  расширяет массив нулями (например, `[42] → [42, 0, 0, 17]`); интерпретатор IR
  (HW4) по-прежнему трактует `i > length` как ошибку выхода за границы. Для JVM-цели
  приоритетна семантика SPEC; `internal/ir/execute.go` не менялся.
- Инициализация пустых массивов на входе в метод выполняется JVM-кодогенератором
  (и разрешена семантикой); эталонный интерпретатор IR ожидает явного присваивания
  массива до чтения.

## CLI и запуск

Требуется JDK 8+ (`java`, `javac`, `jar`). Сборка рантайма:

```sh
sh runtime/build.sh          # javac + jar → runtime/funny-runtime.jar
```

Компиляция и запуск:

```sh
go run ./cmd/compiler compile examples/fin/arithmetic.funny -o out
java -cp "out:./runtime/funny-runtime.jar" Main

go run ./cmd/compiler run examples/step07/growarray.funny --entry grow
go run ./cmd/compiler run examples/fin/arithmetic.funny
go run ./cmd/compiler run examples/fin/arithmetic.funny --opt=false
go run ./cmd/compiler run file.funny --entry f --args "5, true"
go run ./cmd/compiler run file.funny --runtime-asserts
go run ./cmd/compiler run file.funny --class MyModule --classpath ./runtime/funny-runtime.jar

# Translation validation (бонус): SMT-LIB для пар TAC-блоков до/после оптимизаций
go run ./cmd/compiler validate examples/hw4/arithmetic.funny -o /tmp/tv
go run ./cmd/compiler validate examples/hw4/arithmetic.funny --corrupt -o /tmp/tv-corrupt
sh examples/tv/run.sh
```

Флаги: `-o/--out`, `--class`, `--entry` (по умолчанию `main`), `--args`
(значения через запятую; `int`/`true`/`false`; пробелы вокруг значений
допускаются; массивы в `--args` не поддерживаются), `--runtime-asserts`,
`--opt=true|false`, `--classpath` (у `run`), а также команда `validate` с
флагами `-o/--out`, `--corrupt`, `--opt=true|false` (см. раздел Translation
validation ниже). `run` компилирует во временный каталог
и запускает `java -cp "<tmp>:<jar>" Main`, пробрасывая stdout/stderr и код выхода
JVM; необработанные исключения печатаются стандартным стек-трейсом JVM, код выхода
ненулевой. `Main` использует значения `--args`, зашитые на этапе компиляции.
Позиционные аргументы JVM (`java Main ...`):

- 0 аргументов — используются зашитые значения `--args`;
- неполный набор (`0 < args.length < N`, где `N` — число скалярных параметров
  entry) — в `stderr` выводится
  `Main: entry <entry> expects N argument(s): <types>; got M`, процесс
  завершается с кодом `2` (раньше был недокументированный
  `ArrayIndexOutOfBoundsException`);
- полный/избыточный набор (`args.length >= N`) — разбираются первые `N`
  аргументов через `Integer.parseInt`/сравнение с `"true"`, лишние
  игнорируются; не-`int` значение остаётся стандартным
  `NumberFormatException` JVM.

## Translation validation (бонус)

Пакет [`internal/tv`](../internal/tv) и команда
`validate <file|-> [-o dir] [--corrupt] [--opt=false]` проверяют эквивалентность
TAC-блоков до и после оптимизаций из `internal/ir.Optimize`:

- **Правила.** `simplify`: `x+0→x`, `x*1→x`, `x*0→0`, `x-0→x`, `x-x→0`,
  `x/1→x`; `fold` — константное свёртывание. `--corrupt` намеренно ломает одно
  правило `x+0→x` в `x+0→x+1` для демонстрации контрпримера.
- **Кодирование.** Валидируются прямолинейные фрагменты блоков с инструкциями
  `move`/`unary`/`binary` (`+ - * /`, сравнения, `and/or/->`). Входные
  ref-переменные блока объявляются символическими `(declare-const in_<name> Int|Bool)`,
  тело кодируется цепочкой `(define-fun ...)`, для каждого общего dest
  генерируется `(assert (not (= <dest_before> <dest_after>)))`, затем
  `(check-sat)` и `(get-model)`. Используется теория `Int` (математические
  целые, без переполнения `int32`) и `Bool`.
- **Результат.** Z3 возвращает `unsat` для корректной пары (блоки
  эквивалентны) и `sat` с моделью-контрпримером для испорченного правила.
  Файлы `<func>_<label>.smt2` сохраняются в `-o` (по умолчанию `.`); при
  отсутствии `z3` в `PATH` команда печатает пути и команду ручного запуска, а
  Z3-интеграционные тесты явно пропускаются через `t.Skip`.
- **Скрипт.** `sh examples/tv/run.sh` прогоняет `validate` на
  `examples/hw4/arithmetic.funny` и трёх примерах `examples/fin/*`
  (`arithmetic`, `control`, `multireturn`), затем `--corrupt` и проверяет
  ожидаемый `sat (COUNTEREXAMPLE: ...)`; при отсутствии Z3 сообщает об этом и
  только генерирует `.smt2`.
- **Ограничения.** Фрагменты с вызовами, массивами
  (`length`/`index`/`update`), `assert`/`assume` и прочими инструкциями
  пропускаются с примечанием `skipped (unsupported fragment)`; переполнение
  `int32` и семантика деления не моделируются (выбранные правила
  `int32`-безопасны). Демонстрационные SMT-LIB лежат в `examples/tv/`
  (`x_plus_zero.smt2`, `compute_b0.smt2`, `compute_b0_corrupt.smt2`) и
  `internal/tv/testdata/`, а также генерируются CLI.

## Заявленные бонусы

1. **POJO/record для множественного возврата** — классы `<Func>Result` для
   кортежей с массивами; скалярные кортежи используют обязательный `int[]`.
2. **Runtime `assert/assume` по флагу** `--runtime-asserts` — проверки
   вставляются в байт-код, нарушение бросает `AssertionError`; без флага
   предикаты вычисляются и отбрасываются.
3. **Translation validation (peephole)** — пакет `internal/tv`, CLI `validate`
   и `examples/tv/run.sh`: SMT-LIB-кодирование пар TAC-блоков до/после
   `simplify`/`fold`, вызов Z3, `unsat` для корректных правил и `sat` с моделью
   для `--corrupt`; юнит/golden-тесты и Z3-интеграционные тесты.

Дополнительно (не заявлено как отдельный бонус): собственный писатель
class-файлов на Go без внешних зависимостей (версия 49.0 без StackMapTable);
сопутствующие результаты HW5 (модель стека/фреймов Spin) и HW6 (wp/Хоар,
эмпирический чекер) остаются отдельными треками. VC/SMT для контрактов
(`requires`/`ensures`) не реализованы; Z3 используется только в translation
validation.

## Проверка

- `go test ./...` — юнит-тесты class-writer'а (golden-байты + разбор структуры),
  кодогенерации (дескрипторы, ABI `int[]`/POJO, инициализация массивов,
  `with`/`length`, ветвления, `assert`), интеграционные JVM-тесты
  (`compile`→`java`, `run`, позитивные `examples/fin/*`, `growarray`,
  рантайм-исключения, `--runtime-asserts`, `--opt=false`, негативные примеры
  без создания `.class`, разбор `--args`, в том числе неполный набор
  позиционных аргументов → код 2 и сообщение в `stderr`, эквивалентность
  эталонному интерпретатору IR на подмножестве без переполнений). При
  отсутствии работоспособного `java`/`javac` JVM-тесты явно пропускаются через
  `t.Skip`; на macOS Homebrew OpenJDK включается командой
  `export PATH=/opt/homebrew/opt/openjdk/bin:$PATH`.
- Translation validation: `go test ./internal/tv` проверяет golden `.smt2`
  для `x+0→x`, генерацию для реальной пары `compute/b0` из
  `examples/hw4/arithmetic.funny`, пропуск неподдерживаемых фрагментов и
  CLI `validate`; при наличии `z3` в `PATH` — `unsat` для корректной пары и
  `sat` с моделью для `--corrupt`. Без Z3 интеграционный тест пропускается с
  пояснением, а `.smt2`-файлы можно проверить вручную командой `z3 <file>`.
- Ручная проверка: `sh runtime/build.sh`, `javap -v` для сгенерированных
  классов, `java -cp ".:funny-runtime.jar" Main` (при запуске из каталога с
  классами и jar), `go run ./cmd/compiler validate examples/hw4/arithmetic.funny -o /tmp/tv`
  и `sh examples/tv/run.sh`.
