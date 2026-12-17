/* HW5: протокол «запрос–ответ» (ping-pong с ack/timeout) — корректная модель.
 *
 * Параметры (зафиксированы для воспроизводимости):
 *   - ёмкость каналов req_ch / ack_ch: 1;
 *   - число ретранскиссий до отказа: MAX_RETRIES = 3;
 *   - тип сообщения один (mtype MSG): содержимое запроса/ответа несущественно.
 *
 * Допущения:
 *   - планировщик честный (справедливость для живости; см. отчёт HW5);
 *   - канал без потерь (базовый вариант);
 *   - сервер отвечает только на полученный запрос.
 *
 * Связь с моделью Крипке P09-Б:
 *   s0 = idle   (cstate == 0) — клиент в покое;
 *   s1 = req    (cstate == 1, pending) — запрос отправлен, ответ не получен;
 *   s2 = ack    — момент доставки ответа (переход s1 -> s0 через s2);
 *   s3 = error  (err) — в корректной модели недостижимо.
 *
 * Наблюдаемые величины: pending (запрос в полёте), acked (ответ отправлен,
 * не принят), timed_out (зафиксированный отказ), outstanding (число
 * логических незавершённых запросов, == pending).
 * Ключевые свойства: p2 — G (outstanding <= 1) («не более одного
 * незавершённого запроса»); p4 — G (pending -> F !pending) («каждый запрос
 * завершён: подтверждён или отвергнут; зависание в waiting не считается»).
 */

#define MAX_RETRIES 3

mtype = { MSG };

chan req_ch = [1] of { mtype };
chan ack_ch = [1] of { mtype };

/* Наблюдаемые предикаты для LTL.
 * События кодируются устойчивыми предикатами над глобальным состоянием:
 *   req     ~ pending    — запрос «в полёте» (незавершённый запрос);
 *   ack     ~ acked      — ответ отправлен и ещё не принят клиентом;
 *   timeout ~ timed_out  — запрос отвергнут по таймауту.
 * (Парсер ltl-блоков Spin не допускает встроенные функции empty()/len(),
 * поэтому «ack в канале» кодируется явным флагом acked; аналогично число
 * незавершённых запросов кодируется явным счётчиком outstanding.)
 * Счётчик outstanding считает логические незавершённые запросы: инкремент
 * только при новом запросе (не при ретранскрипции), декремент при разрешении
 * (ack или отказ). Инвариант: outstanding == pending (0 или 1), поэтому
 * счётчик не уходит в минус и не переполняется. */
#define idle (cstate == 0)
#define ack  (acked)

bool pending = false;    /* есть незавершённый запрос */
bool acked = false;      /* ответ отправлен, не принят клиентом */
bool timed_out = false;  /* последний запрос отвергнут по таймауту */
bool err = false;        /* состояние ошибки s3 */
byte cstate = 0;         /* состояние клиента: 0 = idle, 1 = waiting */
byte outstanding = 0;    /* число незавершённых запросов (== pending) */

active proctype Client() {
    byte retries;
    do
        /* s0: отправка запроса -> s1 */
        :: atomic {
               cstate == 0;
               req_ch ! MSG;
               pending = true;
               outstanding = outstanding + 1;   /* новый незавершённый запрос */
               timed_out = false;
               retries = 0;
               cstate = 1
           };
        do
            /* s1 -> s2 -> s0: ответ получен */
            :: ack_ch ? MSG ->
                 atomic { acked = false; pending = false; outstanding = outstanding - 1;
                          cstate = 0 };
                 break
            /* таймаут: ретранскиссия или отказ */
            :: timeout ->
                 if
                 :: retries < MAX_RETRIES ->
                      atomic { retries = retries + 1; req_ch ! MSG }
                 :: else ->
                      atomic { timed_out = true; pending = false;
                               outstanding = outstanding - 1; cstate = 0 };
                      break
                 fi
        od
    od
}

active proctype Server() {
    do
        /* ответ только на незавершённый запрос */
        :: req_ch ? MSG -> atomic { ack_ch ! MSG; acked = true }
    od
}

/* Свойства (LTL). G = [], F = <>, \/ = ||.
 * 1-3 — безопасность (G), 4-5 — живость (response). */
ltl p1 { [] (ack -> pending) }                  /* ответ только при незавершённом запросе */
ltl p2 { [] (outstanding <= 1) }                /* не более одного незавершённого запроса */
ltl p3 { [] !err }                              /* состояние ошибки недостижимо */
ltl p4 { [] (pending -> <> !pending) }          /* каждый запрос завершён: ack или отказ;
                                                   зависание в waiting решением не считается */
ltl p5 { [] (pending -> <> ack) }                /* каждый запрос подтверждён */
