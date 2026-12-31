------------------------------ MODULE V2 ------------------------------
EXTENDS Naturals
\* One tuple keeps the dump format independent of variable ordering.
\* mode 1 join, 2 race, 3 review, 4 loop. Decimal path digits encode events.
\* mask records observed replies. Result codes are open, left, right,
\* joined, canceled, retired, approved and failed, respectively.
VARIABLE s
mode == s[1]
path == s[2]
mask == s[3]
result == s[4]
Init == \E m \in 1..4: s = <<m,1,0,0>>
Step(e,seen,out) == s' = <<mode,10*path+e,seen,out>>
Group(e) ==
 LET side == IF e \in {1,7} THEN 1 ELSE 2
     seen == mask+side
 IN CASE result # 0 \/ (mask = side /\ e # 3) -> Step(e,mask,result)
      [] e = 3 -> Step(e,mask,4)
      [] mode = 1 -> Step(e,seen,IF e>2 THEN 7 ELSE IF seen=3 THEN 3 ELSE 0)
      [] OTHER -> Step(e,seen,IF e<=2 THEN e ELSE IF seen=3 THEN 7 ELSE 0)
Review(e) ==
 CASE e = 1 -> Step(e,1,result)
   [] e = 4 /\ result = 0 -> Step(e,mask,5)
   [] e = 5 -> Step(e,mask,result)
   [] e = 6 /\ mask = 1 /\ result = 0 -> Step(e,mask,6)
   [] OTHER -> Step(e,mask,result)
\* Loop events: 1 continue despite false guard, 2 break despite true
\* guard, 3 return and repeat, 4 return and stop. Count visits in mask.
Loop(e) ==
 CASE result # 0 -> Step(e,mask,result)
   [] e \in {2,4} -> Step(e,mask+1,8)
   [] mask = 2 -> Step(e,3,9)
   [] OTHER -> Step(e,mask+1,0)
Advance == /\ path < 10000
           /\ IF mode = 4 THEN \E e \in 1..4: Loop(e)
              ELSE IF mode = 3 THEN \E e \in {1,4,5,6}: Review(e)
              ELSE \E e \in {1,2,3,7,8}: Group(e)
Next == Advance \/ (path >= 10000 /\ UNCHANGED s)
Spec == Init /\ [][Next]_s
Bounded == mode = 4 => (mask <= 3 /\ (result = 9 => mask = 3) /\ (mask = 3 => result # 0))
Complete == (result = 3 => mask = 3) /\ (result = 6 => mask = 1)
Final == [][result # 0 => s'[4] = result]_s
==========================================================================
