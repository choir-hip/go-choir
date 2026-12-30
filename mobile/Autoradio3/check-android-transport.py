"""Run with one adb test phone and a long Autoradio story already playing."""
import re
import subprocess
import time

APP = 'news.choir.autoradio.clean'


def shell(*args):
    return subprocess.check_output(['adb', 'shell', *args], text=True, timeout=10)


def snapshot():
    dump = shell('dumpsys', 'media_session')
    if 'Media button session is ' + APP + '/Story ' not in dump:
        raise RuntimeError('Autoradio must own the media buttons')
    lines = dump.split('package=' + APP + '\n')
    if len(lines) != 2:
        raise RuntimeError('Expected a single Autoradio session')
    block = '\n'.join(lines[1].splitlines()[:16])
    state = re.search(r'state=PlaybackState \{state=(\w+)\(\d+\), position=(\d+)', block)
    title = re.search(r'metadata: .*description=(.+), Autoradio, Choir', block)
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


def main():
    state, _, title = snapshot()
    focus = shell('dumpsys', 'window')
    if state != 'PLAYING' or not re.search(r'mCurrentFocus=.*' + re.escape(APP) + '/', focus):
        raise RuntimeError('Start Autoradio in the foreground')
    shell('input', 'keyevent', 'KEYCODE_HOME')
    time.sleep(2)
    if re.search(r'mCurrentFocus=.*' + re.escape(APP) + '/', shell('dumpsys', 'window')):
        raise RuntimeError('Autoradio is still in front')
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
