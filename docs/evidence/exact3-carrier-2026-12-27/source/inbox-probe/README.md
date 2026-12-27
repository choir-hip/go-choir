# M2 inbox layout fixture (separate disposable spike)

Source of the separate throwaway inbox layout probe reported in
[exact3-port-texture.md](../../../exact3-port-texture.md#port-inbox-layout-probe--disposable-fixture-m2-inbox-experiment).
It was built in independent scratch projects, not inside the Port Carrier
project, and asks one question: can an incoming layout change preserve an
unsent draft, focus and playback? It is a tiny mock fixture, not an inbox
screen, persistence design, account model, branch model or Autoradio shell.

- `shared/app.contract`, `shared/module.contract`: shared layout/draft/playing
  state, visible list rows, draft input, Play/Stop buttons and a one-pixel
  bus module. No persistence and no real inbox data.
- `ios/`, `android/`, `web/`: polling of `/probe/layout`, real short-tone
  playback (AVAudioPlayer, Android MediaPlayer, Web Audio oscillator),
  focus/draft logging. The iPhone probe was installed over the existing test
  bundle ID only to retain local-network permission and used programmatic
  shared control events; Moto used real adb touches and text.
- `fixture/inbox-server.py`: minimal `/probe/layout` JSON fixture with an
  optional delay file for interrupting a pending request; no auth or state
  beyond a layout string and delay.
