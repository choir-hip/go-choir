"""Run with one adb test phone and a long Autoradio story already playing."""
import argparse
import re
import subprocess
import time

APP = 'news.choir.autoradio.clean'


def shell(*args):
    return subprocess.check_output(['adb', 'shell', *args], text=True, timeout=10)


def snapshot():
    dump = shell('dumpsys', 'media_session')
    if 'Media button session is ' + APP + '/AutoradioDeck ' not in dump:
        raise RuntimeError('Autoradio must own the media buttons')
    lines = dump.split('package=' + APP + '\n')
    if len(lines) != 2:
        raise RuntimeError('Expected a single Autoradio session')
    block = '\n'.join(lines[1].splitlines()[:16])
    state = re.search(r'state=PlaybackState \{state=(\w+)\(\d+\), position=(\d+)', block)
    title = re.search(r'metadata: .*description=(.+), (?:Autopaper|Shows|Autoradio), Choir', block)
    if not state or not title:
        raise RuntimeError('No programme state or metadata')
    return state[1], int(state[2]), title[1]


def dispatch(key, expected, title):
    if snapshot()[2] != title:
        raise RuntimeError('Story changed during probe')
    shell('cmd', 'media_session', 'dispatch', key)
    time.sleep(0.6)
    state, position, current = snapshot()
    if state != expected or current != title:
        raise RuntimeError('Playback state or story did not match')
    print(state, position, 'ms')
    return position


def measure_advance(title):
    """Observe a natural transition. Never dispatch a key when ownership is absent."""
    last_playing = time.monotonic()
    deadline = last_playing + 100
    missing = 0
    while time.monotonic() < deadline:
        time.sleep(0.1)
        try:
            state, _, current = snapshot()
        except RuntimeError:
            missing += 1
            continue
        now = time.monotonic()
        if state != 'PLAYING':
            continue
        if current != title:
            if not re.search(r'mCurrentFocus=.*' + re.escape(APP) + '/', shell('dumpsys', 'window')):
                raise RuntimeError('Autoradio left the foreground')
            print('Title transition', round(1000 * (now - last_playing)), 'ms,',
                  missing, 'polls without a readable programme session')
            return
        last_playing = now
    raise RuntimeError('No new playing title observed in 100 seconds')


def background_advance(title):
    # Continue only while this test app owns the media buttons. A missing
    # sample at a boundary is a failure even if a new session appears later.
    for i in range(2):
        deadline = time.monotonic() + 100
        while time.monotonic() < deadline:
            time.sleep(0.25)
            state, _, current = snapshot()
            if state != 'PLAYING':
                raise RuntimeError('Programme stopped offscreen')
            if current == title:
                continue
            if re.search(r'mCurrentFocus=.*' + re.escape(APP) + '/', shell('dumpsys', 'window')):
                raise RuntimeError('Programme returned to the foreground')
            print('Offscreen transition', i + 1, 'observed', flush=True)
            title = current
            break
        else:
            raise RuntimeError('No offscreen transition observed in 100 seconds')
    time.sleep(1.5)
    return title


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--background-advance', action='store_true',
                      help='Require two offscreen title changes before testing system transport')
    mode.add_argument('--advance', action='store_true',
                        help='Observe the next playing title in foreground and leave it playing')
    args = parser.parse_args()
    state, _, title = snapshot()
    focus = shell('dumpsys', 'window')
    if state != 'PLAYING' or not re.search(r'mCurrentFocus=.*' + re.escape(APP) + '/', focus):
        raise RuntimeError('Start Autoradio in the foreground')
    if args.advance:
        return measure_advance(title)
    shell('input', 'keyevent', 'KEYCODE_HOME')
    time.sleep(2)
    if re.search(r'mCurrentFocus=.*' + re.escape(APP) + '/', shell('dumpsys', 'window')):
        raise RuntimeError('Autoradio is still in front')
    if args.background_advance:
        title = background_advance(title)
    paused = dispatch('pause', 'PAUSED', title)
    time.sleep(1)
    resumed = dispatch('play', 'PLAYING', title)
    time.sleep(1)
    later = dispatch('pause', 'PAUSED', title)
    if paused < 1000 or abs(paused - resumed) > 250 or later - resumed < 900:
        raise RuntimeError('Expected continuous position and progress after Resume')
    print('Same story, resumed in background, left paused.')


if __name__ == '__main__':
    main()
