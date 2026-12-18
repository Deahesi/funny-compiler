; translation validation: before vs after
; theory: Int (mathematical integers, no int32 overflow) and Bool
(set-logic ALL)
(declare-const in_x Int)
(define-fun before_t () Int (+ in_x 0))
(define-fun after_t () Int in_x)
(assert (not (= before_t after_t)))
(check-sat)
(get-model)
