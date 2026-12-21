# PREEN LABS Arduino Uno Shield — Pinout Map

Hardware notes for the **PREEN LABS** L293D Arduino Uno Motor Shield (`MOTOR1`, `MOTOR2`, RJ ports `1`, `2`, `3`, buzzer, and onboard LED).

---

## Confirmed & Observed Pin Mapping

| Arduino Pin | Observed Function | Notes |
| :--- | :--- | :--- |
| **`D9`** | Buzzer / Port 1 | Beeped when driven `HIGH`; `Pin 9 -> 0` observed on Port 1 input test |
| **`D5, D6, D10, D11`** | L293D Enable/Direction + Shield LED | Holding all 4 `HIGH` lit the pink/RGB LED and enabled `D7`/`D8` wheel motion |
| **`D7`** | Left wheel (`MOTOR2`) | Spun left wheel when `D5, D6, D10, D11` were `HIGH` |
| **`D8`** | Right wheel (`MOTOR1`) | Spun right wheel when `D5, D6, D10, D11` were `HIGH` |
| **`D3, D4, D12, A0–A5`** | *To be mapped* | Use [`pin-stepper.ino`](pin-stepper.ino) to identify each pin |

---

## Better Ways Than Guessing Pins

1. **Multimeter Continuity / PCB Trace Check (Fastest & Exact):**
   With the shield unplugged, use a multimeter in continuity mode between the **L293D** control pins (Pin 1 `EN1,2`, Pin 2 `1A`, Pin 7 `2A`, Pin 9 `EN3,4`, Pin 10 `3A`, Pin 15 `4A`) and the Arduino header pins (`D2–D13`, `A0–A5`). That gives the 100% exact hardware wiring in 30 seconds.
2. **Interactive Pin Stepper ([`pin-stepper.ino`](pin-stepper.ino)):**
   Flash `pin-stepper.ino` and send `n` (or press `D2`) in Serial Monitor (`9600` baud) to step one pin at a time, or send `e` to hold `D5, D6, D10, D11` `HIGH` while stepping.
