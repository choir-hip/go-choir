# The phone's free space never reaches Voice and models

Date: 2026-12-23. Status: open.

**Problem.** Voice and models and first-run setup are written to warn, and
refuse to start, when a download will not fit. On a phone that never happens.

**Evidence.** Shared code reads `freeStorageBytes` from the voice facts
(`mobile/AutoradioLab/onboarding.ts`, `models.ts`). Native code reads the free
space (`DeviceProfile.current()`, `mobile/exact-package/apple/Kit/VoiceSetup.swift`)
and uses it itself, but `facts()` in `AutoradioModule+Onboarding.swift` does not
send it. `memoryBytes` is not sent either; native already picks models by
memory, so that one changes nothing a person needs. Read in the code, not seen
on a device.

**Belief.** Sending the number alone is wrong. It was tried on 2026-12-24 and
taken out in review: shared code counts every file that is not ready at its full
size, so a phone with 850 MB of a 1 GB model already on disk would be refused the
last 150 MB, and a complete file whose check failed would be refused a retry that
fetches nothing. The facts must also say how much of each file is on disk, and
the check must count only what is left.

**Remaining error.** The free space must be read at the start and end of a run
and after a removal, not on every tick of the microphone check. The figure iOS
gives has not been compared with what a download can use.
