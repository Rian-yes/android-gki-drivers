// Interactive Pin Stepper for PREEN LABS Arduino Uno Shield
// Press button on D2 (or send 'n' / Enter in Serial Monitor @ 9600) to step to the next pin.
// Send 'e' to toggle EN-mode (holds D5,D6,D10,D11 HIGH while stepping other pins).

const int BTN_PIN = 2;
const int testPins[] = {3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, A0, A1, A2, A3, A4, A5};
const int NUM_PINS = sizeof(testPins) / sizeof(testPins[0]);

int idx = -1;
bool enMode = false;
int lastBtn = HIGH;
unsigned long lastDebounce = 0;

void allOff() {
  for (int i = 0; i < NUM_PINS; i++) {
    if (testPins[i] == BTN_PIN) continue;
    pinMode(testPins[i], OUTPUT);
    digitalWrite(testPins[i], LOW);
  }
}

void stepNext() {
  allOff();
  if (enMode) {
    int en[] = {5, 6, 10, 11};
    for (int i = 0; i < 4; i++) digitalWrite(en[i], HIGH);
  }
  idx = (idx + 1) % NUM_PINS;
  int p = testPins[idx];
  digitalWrite(p, HIGH);
  Serial.print(enMode ? "[EN=5,6,10,11 HIGH] " : "[SINGLE] ");
  Serial.print("Pin HIGH -> ");
  if (p >= A0) {
    Serial.print("A"); Serial.println(p - A0);
  } else {
    Serial.print("D"); Serial.println(p);
  }
}

void setup() {
  Serial.begin(9600);
  pinMode(BTN_PIN, INPUT_PULLUP);
  allOff();
  Serial.println("Ready! Send 'n' (or press D2) to step pins, 'e' to toggle EN=5,6,10,11 mode, '0' for all OFF.");
}

void loop() {
  int reading = digitalRead(BTN_PIN);
  if (reading == LOW && lastBtn == HIGH && (millis() - lastDebounce) > 80) {
    lastDebounce = millis();
    stepNext();
  }
  lastBtn = reading;

  if (Serial.available() > 0) {
    char c = Serial.read();
    if (c == 'n' || c == '\n') stepNext();
    else if (c == 'e') { enMode = !enMode; Serial.print("enMode="); Serial.println(enMode); }
    else if (c == '0') { allOff(); Serial.println("All pins LOW."); }
  }
}
