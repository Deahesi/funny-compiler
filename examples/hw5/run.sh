#!/bin/sh
# HW5: темпоральные спецификации и проверка моделей (Spin) — полный прогон.
#
# Запуск из корня репозитория:  sh examples/hw5/run.sh
# Требуется: spin (brew install spin) и cc из Xcode Command Line Tools.
#
# Промежуточные артефакты (pan.c, pan, *.trail) создаются в examples/hw5/.build/
# и не являются результатами; в examples/hw5/logs/ сохраняются только
# текстовые отчёты прогонов.

set -u

DIR=$(cd "$(dirname "$0")" && pwd)
LOGS="$DIR/logs"
BUILD="$DIR/.build"
CLAIMS="p1 p2 p3 p4 p5"
mkdir -p "$LOGS" "$BUILD"

# Фиксация версий инструментов в артефактах прогона.
{
    echo "== spin -V =="
    spin -V
    echo "== cc --version =="
    cc --version
} > "$LOGS/versions.txt" 2>&1

# prep <имя> <файл модели> <доп. флаги cc>: spin -a + компиляция pan
prep() {
    name=$1
    src=$2
    extra=$3
    work="$BUILD/$name"
    rm -rf "$work"
    mkdir -p "$work"
    cp "$src" "$work/$name.pml"
    (
        cd "$work" || exit 1
        spin -a "$name.pml" > spin_a.log 2>&1
        # shellcheck disable=SC2086
        cc -O2 $extra -o pan pan.c > cc.log 2>&1
        # BFS-вариант: для свойств безопасности находит кратчайший контрпример
        # shellcheck disable=SC2086
        cc -O2 $extra -DBFS -o pan_bfs pan.c >> cc.log 2>&1
    )
}

# panrun <имя> <claim> <лог>: ./pan -a -N claim с замером времени
panrun() {
    name=$1
    claim=$2
    log=$3
    (
        cd "$BUILD/$name" || exit 1
        { /usr/bin/time -p ./pan -a -N "$claim"; } > "$log" 2>&1
    )
}

# check <имя> <claim>: полный прогон + guided-трейл при нарушении
check() {
    name=$1
    claim=$2
    log="$LOGS/${name}_${claim}.txt"
    panrun "$name" "$claim" "$log"
    if grep -q "errors: 0" "$log"; then
        echo "[$name/$claim] свойство выполнено"
    else
        echo "[$name/$claim] НАРУШЕНО (трейл: ${name}_${claim}_trail.txt)"
        (
            cd "$BUILD/$name" || exit 1
            # replay: claim выбирается автоматически по pan.trail
            spin -t -p -g "$name.pml" \
                > "$LOGS/${name}_${claim}_trail.txt" 2>&1
            # сокращение контрпримера:
            #  - безопасность: BFS-обход даёт кратчайший путь до ошибки;
            #  - живость: pan -i (итеративное уменьшение глубины, приближённо).
            rm -f pan.trail
            case "$claim" in
            p1|p2|p3)
                { /usr/bin/time -p ./pan_bfs -N "$claim"; } \
                    > "$LOGS/${name}_${claim}_min.txt" 2>&1
                ;;
            *)
                { /usr/bin/time -p ./pan -a -N "$claim" -i; } \
                    > "$LOGS/${name}_${claim}_min.txt" 2>&1
                ;;
            esac
            spin -t -p -g "$name.pml" \
                > "$LOGS/${name}_${claim}_trail_min.txt" 2>&1
        )
    fi
}

echo "== Подготовка моделей =="
prep protocol "$DIR/protocol.pml" ""
prep protocol_broken "$DIR/protocol_broken.pml" ""

echo "== Корректная модель: 5 свойств =="
for c in $CLAIMS; do check protocol "$c"; done

echo "== Мутации: 5 свойств =="
for c in $CLAIMS; do check protocol_broken "$c"; done

echo "== Справедливость (-f) для живости (p4, p5) =="
for name in protocol protocol_broken; do
    for c in p4 p5; do
        (
            cd "$BUILD/$name" || exit 1
            { /usr/bin/time -p ./pan -a -f -N "$c"; } \
                > "$LOGS/${name}_${c}_fair.txt" 2>&1
        )
        if grep -q "errors: 0" "$LOGS/${name}_${c}_fair.txt"; then
            echo "[$name/$c/-f] свойство выполнено"
        else
            echo "[$name/$c/-f] НАРУШЕНО"
        fi
    done
done

echo "== Эксперименты с опциями (claim p4, полный обход) =="
prep protocol_nored "$DIR/protocol.pml" "-DNOREDUCE"
prep protocol_bit "$DIR/protocol.pml" "-DBITSTATE"
prep broken_nored "$DIR/protocol_broken.pml" "-DNOREDUCE"
prep broken_bit "$DIR/protocol_broken.pml" "-DBITSTATE"
# увеличенный параметр: MAX_RETRIES 3 -> 255
sed 's/#define MAX_RETRIES 3/#define MAX_RETRIES 255/' \
    "$DIR/protocol_broken.pml" > "$BUILD/protocol_broken_big.pml"
prep big_default "$BUILD/protocol_broken_big.pml" ""
prep big_nored "$BUILD/protocol_broken_big.pml" "-DNOREDUCE"
prep big_bit "$BUILD/protocol_broken_big.pml" "-DBITSTATE"

panrun protocol p4 "$LOGS/exp_protocol_default.txt"
panrun protocol_nored p4 "$LOGS/exp_protocol_noreduce.txt"
panrun protocol_bit p4 "$LOGS/exp_protocol_bitstate.txt"
panrun protocol_broken p4 "$LOGS/exp_broken_default.txt"
panrun broken_nored p4 "$LOGS/exp_broken_noreduce.txt"
panrun broken_bit p4 "$LOGS/exp_broken_bitstate.txt"
panrun big_default p4 "$LOGS/exp_big_default.txt"
panrun big_nored p4 "$LOGS/exp_big_noreduce.txt"
panrun big_bit p4 "$LOGS/exp_big_bitstate.txt"

echo "Готово. Логи: examples/hw5/logs/ (текстовые отчёты прогонов)."
