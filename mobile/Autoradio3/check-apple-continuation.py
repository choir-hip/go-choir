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


def finalized(path):
    # AVAudioFile patches the CAF data chunk length when closed.
    with path.open('rb') as stream:
        if stream.read(8)[:4] != b'caff':
            return False
        while len(header := stream.read(12)) == 12:
            length = int.from_bytes(header[4:], 'big', signed=True)
            if length < 0:
                return False
            if header[:4] == b'data':
                return length > 4 and stream.tell() + length == stream.seek(0, 2)
            stream.seek(length, 1)
        return False


def wait_for(previous):
    deadline = time.monotonic() + 100
    while time.monotonic() < deadline:
        for path in directory.glob('*.caf'):
            if path in stale or path.stem.partition('_')[2] != previous:
                continue
            try:
                if finalized(path):
                    return path.stem.split('_')[0]
            except FileNotFoundError:
                pass
        time.sleep(0.2)
    raise RuntimeError('Expected next linked speech file')


stale = set(directory.glob('*.caf'))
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
