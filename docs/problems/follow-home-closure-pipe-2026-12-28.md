# A matching controller can fail the closure check

CI runs 52251287108 and 52259901828 reported a broken pipe in the home
follow check. The latter returned 1 instead of 75 during recovery case
23. The script enables pipefail and sends the full closure to a quiet
grep. An early exact match can close the reader while printf is writing.
The result can look like a controller outside its closure. Exercise an
early match with a tail larger than a pipe and retain case 19 for a
missing binary. This is a local fixture and CI observation. No live
home switch failure has been established.
