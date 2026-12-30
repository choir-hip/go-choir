"""With the slim simulator on Radio and idle, run under the Mac build lock.
Give the simulator UDID, its idb companion socket and the Play coordinates.
Leaves the app offscreen. Shut down that simulator after the check.
"""
import subprocess
import sys
import time
from pathlib import Path

device, socket, x, y = sys.argv[1:]
app = 'news.choir.autoradio.clean'
data = subprocess.check_output(['xcrun', 'simctl', 'get_app_container', device, app, 'data'], text=True)
directory = Path(data.strip()) / 'tmp' / 'autoradio'


def ui(*args):
    subprocess.run(['idb', '--companion', socket, 'ui', *args], check=True, timeout=15)


def wait_for(previous):
    deadline = time.monotonic() + 100
    while time.monotonic() < deadline:
        for path in directory.glob('*.caf'):
            if path.stem.partition('_')[2] != previous:
                continue
            try:
                if path.stat().st_size > 4096:
                    return path.stem.split('_')[0]
            except FileNotFoundError:
                pass
        time.sleep(0.2)
    raise RuntimeError('Expected next linked speech file')


if list(directory.glob('*.caf')):
    raise RuntimeError('Start with a stopped programme and empty speech directory')
ui('tap', x, y)
first = wait_for('')
second = wait_for(first)
ui('button', 'HOME')
if not (directory / (first + '.caf')).exists():
    raise RuntimeError('First summary finished before Home')
start = time.monotonic()
for n in (3, 4):
    second = wait_for(second)
    print('Offscreen render', n, 'at', round(time.monotonic() - start, 2), 'seconds', flush=True)
