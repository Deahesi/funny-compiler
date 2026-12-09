/* HW5: «сломанная» модель — мутации для контрпримеров.
 *
 * Параметры совпадают с protocol.pml: ёмкость каналов 1, MAX_RETRIES = 3.
 *
 * Мутации (относительно protocol.pml):
 *   A — сервер может отправить ack без незавершённого запроса
 *       -> нарушение безопасности p1, КОНЕЧНЫЙ контрпример;
 *   B — среда может потерять запрос (без этого таймаут недостижим:
 *       в модели без потерь pan показывает ветку таймаута как unreached),
 *       а клиент после таймаута не ретранслирует, а остаётся в waiting
 *       -> нарушение живости p5, БЕСКОНЕЧНЫЙ контрпример «префикс + цикл»
 *       (клиент вечно крутится на ветке timeout, запрос не подтверждён);
 *   C — после исчерпания ретранскиссий отказ ведёт в err (s3)
 *       -> достижимая ошибка, контрпример для p3.
 *
 * Ожидаемые вердикты: p1 НАРУШЕНО (A), p3 НАРУШЕНО (C), p5 НАРУШЕНО (B/C);
 * p2 выполнено; p4 («решён или отвергнут») выполнено: после первого таймаута
 * выставляется timed_out, поэтому даже «зависший» клиент получает решение.
 */

#define MAX_RETRIES 3

mtype = { MSG };

chan req_ch = [1] of { mtype };
chan ack_ch = [1] of { mtype };

/* Наблюдаемые предикаты (кодирование как в protocol.pml):
 * req ~ pending, ack ~ acked, timeout ~ timed_out. */
#define idle (cstate == 0)
#define ack  (acked)

bool pending = false;
bool acked = false;
bool timed_out = false;
bool err = false;
byte cstate = 0;

active proctype Client() {
    byte retries;
    do
        :: atomic {
               cstate == 0;
               req_ch ! MSG;
               pending = true;
               timed_out = false;
               retries = 0;
               cstate = 1
           };
        do
            :: ack_ch ? MSG ->
                 atomic { acked = false; pending = false; cstate = 0 };
                 break
            :: timeout ->
                 if
                 :: retries < MAX_RETRIES ->
                      atomic { retries = retries + 1; req_ch ! MSG }
                 :: retries >= MAX_RETRIES ->
                      /* МУТАЦИЯ C: отказ ведёт в состояние ошибки s3 */
                      atomic { timed_out = true; pending = false;
                               cstate = 0; err = true };
                      break
                 :: /* МУТАЦИЯ B: не ретранслировать — остаться в waiting
                       (отказ зафиксирован, но клиент не покидает s1) */
                      atomic { timed_out = true }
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
ltl p2 { [] (idle -> !pending) }                 /* в покое нет незавершённых запросов */
ltl p3 { [] !err }                              /* состояние ошибки недостижимо */
ltl p4 { [] (pending -> <> (ack || timed_out)) } /* каждый запрос решён: ack или отказ */
ltl p5 { [] (pending -> <> ack) }                /* каждый запрос подтверждён */
