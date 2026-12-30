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
cards = [n for n in nodes if label(n).startswith('Read ') and n.get('clickable') == 'true']
assert cards, 'missing readable story'
for i, card in enumerate(cards):
    x, y, right, bottom = bounds(card)
    if i:
        assert bounds(cards[i-1])[3] <= y, 'overlapping tap targets'
    title = label(card)[5:]
    headline = next(n for n in nodes if label(n) == title)
    left, top, end, base = bounds(headline)
    assert x <= left < end <= right and y <= top < base <= bottom, 'headline escapes tap target'
print(len(cards), 'visible story targets contain their headlines')
