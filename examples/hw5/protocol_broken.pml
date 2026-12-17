/* HW5: «сломанная» модель — мутации для контрпримеров.
 *
 * Параметры совпадают с protocol.pml: ёмкость каналов 1, MAX_RETRIES = 3.
 *
 * Мутации (относительно protocol.pml):
 *   A — сервер может отправить ack без незавершённого запроса
 *       -> нарушение безопасности p1, КОНЕЧНЫЙ контрпример;
 *   B — среда может потерять запрос (без этого таймаут недостижим:
 *       в модели без потерь pan показывает ветку таймаута как unreached),
 *       а клиент после таймаута не ретранслирует и не фиксирует отказ,
 *       а остаётся в waiting
 *       -> нарушение живости p4 и p5, БЕСКОНЕЧНЫЙ контрпример «префикс + цикл»
 *       (клиент вечно крутится на ветке timeout, запрос не завершён и не
 *       подтверждён);
 *   C — после исчерпания ретранскиссий отказ ведёт в err (s3)
 *       -> достижимая ошибка, контрпример для p3.
 *
 * Ожидаемые вердикты: p1 НАРУШЕНО (A), p3 НАРУШЕНО (C), p4 НАРУШЕНО (B),
 * p5 НАРУШЕНО (B/C); p2 выполнено.
 */

#define MAX_RETRIES 3

mtype = { MSG };

chan req_ch = [1] of { mtype };
chan ack_ch = [1] of { mtype };

/* Наблюдаемые предикаты (кодирование как в protocol.pml):
 * req ~ pending, ack ~ acked, timeout ~ timed_out.
 * outstanding — число логических незавершённых запросов (== pending):
 * инкремент только при новом запросе, декремент при ack или отказе;
 * ретранскрипция счётчик не трогает. */
#define idle (cstate == 0)
#define ack  (acked)

bool pending = false;
bool acked = false;
bool timed_out = false;
bool err = false;
byte cstate = 0;
byte outstanding = 0;

active proctype Client() {
    byte retries;
    do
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
            :: ack_ch ? MSG ->
                 atomic { acked = false; pending = false; outstanding = outstanding - 1;
                          cstate = 0 };
                 break
            :: timeout ->
                 if
                 :: retries < MAX_RETRIES ->
                      atomic { retries = retries + 1; req_ch ! MSG }
                 :: retries >= MAX_RETRIES ->
                      /* МУТАЦИЯ C: отказ ведёт в состояние ошибки s3 */
                      atomic { timed_out = true; pending = false;
                               outstanding = outstanding - 1; cstate = 0; err = true };
                      break
                 :: /* МУТАЦИЯ B: зависание — не ретранслирует и не фиксирует
                       отказ; клиент остаётся в waiting (s1) */
                      atomic { skip }
                 fi
        od
    od
}

active proctype Server() {
    do
        :: req_ch ? MSG -> atomic { ack_ch ! MSG; acked = true }
        :: /* МУТАЦИЯ A: спонтанный ответ без незавершённого запроса
              (guard — одно составное условие: если оно ложно, сервер просто
              рассматривает другие ветки, а не «виснет» внутри atomic) */
           atomic { cstate == 0 && empty(req_ch); ack_ch ! MSG; acked = true }
        :: /* часть мутации B: среда теряет запрос */
           req_ch ? MSG -> skip
    od
}

/* Те же 5 свойств, что и в protocol.pml. */
ltl p1 { [] (ack -> pending) }                  /* ответ только при незавершённом запросе */
ltl p2 { [] (outstanding <= 1) }                /* не более одного незавершённого запроса */
ltl p3 { [] !err }                              /* состояние ошибки недостижимо */
ltl p4 { [] (pending -> <> !pending) }          /* каждый запрос завершён: ack или отказ;
                                                   зависание в waiting решением не считается */
ltl p5 { [] (pending -> <> ack) }                /* каждый запрос подтверждён */
