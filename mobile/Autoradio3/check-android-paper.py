"""Run on an adb test phone at the top of a loaded native front page."""
import re
import subprocess
import xml.etree.ElementTree as ET

raw = subprocess.check_output(['adb', 'exec-out', 'uiautomator', 'dump', '/dev/tty'],
                              text=True, timeout=15)
root = ET.fromstring(raw.split('</hierarchy>')[0] + '</hierarchy>')
nodes = [n for n in root.iter('node') if n.get('package') == 'news.choir.autoradio.clean']


def bounds(node):
    return tuple(map(int, re.findall(r'\d+', node.get('bounds'))))


def label(node):
    return node.get('content-desc') or node.get('text') or ''


assert any(label(n) == 'AUTOPAPER' for n in nodes)
density = int(subprocess.check_output(['adb', 'shell', 'wm', 'density'],
                                      text=True).split()[-1]) / 160
cards = [n for n in nodes if label(n).startswith('Read ') and n.get('class') == 'android.widget.Button']
assert cards, 'missing story controls'
viewport = next(bounds(n) for n in nodes if n.get('scrollable') == 'true')
for i, card in enumerate(cards):
    x, y, right, bottom = bounds(card)
    assert (x, right) == (viewport[0], viewport[2]), 'partial width'
    if i:
        assert bounds(cards[i - 1])[3] <= y, 'overlapping tap targets'
    if bottom < viewport[3] or i == 0:
        assert bottom - y >= int(48 * density), 'short tap target'
    texts = [n for n in card.iter('node') if n is not card and label(n)]
    if bottom < viewport[3]:
        assert len(texts) >= 2, 'complete card needs title and summary'
    if texts:
        assert label(card) == 'Read ' + label(texts[0]), 'wrong story label'
    for text in texts:
        left, top, end, base = bounds(text)
        assert x <= left < end <= right and y <= top < base <= bottom, 'text escapes tap target'
print(len(cards), 'visible story targets contain their text')
