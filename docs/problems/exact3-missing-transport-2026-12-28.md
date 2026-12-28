# Exact 3 listening controls

The first journey in the Autoradio 1 spec requires speed, seek and Previous.
The clean client at 1bd034a614 can play and skip ahead but has no such controls.
Use the already selected verified audio element. Check pause, restart at local
zero, bounded forward/backward movement, rate, and unchanged queue and media
request count. A cut must never seek into raw episode bytes. This is an orange
shared Exact change, reversible by reverting before public routing.

### Speed after reload

The clean client keeps speed only in component memory. The Exact 2 Web
player reads a saved preference. After selecting 1.5×, reopen the clean
radio and check the newly verified audio itself. Do not bring back the
last selection, a playing state or downloaded episode bytes on reload.
