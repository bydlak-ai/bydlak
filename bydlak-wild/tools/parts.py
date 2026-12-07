"""Shared markup for the wild layer: the żubr symbols, the forest and the crown.
   wildify.py pastes these into the screens; colours come from theme tokens in wild.css."""
import re, random, os
HERE = os.path.dirname(os.path.abspath(__file__))
SRC = open(os.path.join(HERE, '..', '..', 'bydlak-redesign', 'assets', 'bison.svg')).read()
P = re.findall(r'<path d="([^"]*)"/>', SRC)
FUR, HIDE = P[2:7], P[7:]                       # P[0] brackets, P[1] prompt chevron
fur = ''.join(f'<path d="{d}"/>' for d in FUR)
hide = ''.join(f'<path d="{d}"/>' for d in HIDE)

DEFS = f'''<svg width="0" height="0" style="position:absolute" aria-hidden="true"><defs>
<symbol id="bydlak-zubr" viewBox="255 115 1040 800"><g style="fill:var(--zubr-fur)">{fur}</g><g style="fill:var(--zubr-hide)">{hide}</g></symbol>
<symbol id="bydlak-mark" viewBox="232 -34 1090 1090"><rect x="232" y="-34" width="1090" height="1090" rx="172" style="fill:var(--zubr-ground)"/><g style="fill:var(--zubr-fur)"><path d="{P[0]}"/><path d="{P[1]}"/><rect x="462" y="264" width="103" height="25" rx="3"/>{fur}</g><g style="fill:var(--zubr-hide)">{hide}</g></symbol>
</defs></svg>'''

def mark(size, extra=''):
    return f'<svg class="mark" width="{size}" height="{size}" aria-hidden="true"{extra}><use href="#bydlak-mark"/></svg>'

def zubr(cls='zubr', extra=''):
    return f'<svg class="{cls}" aria-hidden="true"{extra}><use href="#bydlak-zubr"/></svg>'

def treeline(seed, base, hmin, hmax, step):
    r = random.Random(seed); d = f'M0 120V{base}'; x = 0
    while x < 1460:
        h = r.uniform(hmin, hmax); w = h * r.uniform(.32, .42)
        t = base - h
        # a pine: three tiers
        d += f'L{x:.0f} {base}L{x+w*.5:.0f} {t:.0f}L{x+w:.0f} {base}'
        x += w * r.uniform(.55, 1.0) + step * r.random()
    return d + 'V120Z'

FOREST = f'''<svg class="forest" viewBox="0 0 1440 120" preserveAspectRatio="xMidYMax slice" aria-hidden="true">
<path class="far" d="{treeline(3, 112, 40, 95, 10)}"/><path class="near" d="{treeline(7, 120, 22, 62, 22)}"/></svg>'''

CROWN = '<svg class="crown" viewBox="0 0 48 34" aria-hidden="true"><path d="M3 29 1 7l12 10L24 1l11 16 12-10-2 22Z" style="fill:var(--accent);stroke:var(--bg);stroke-width:2.5;stroke-linejoin:round"/><circle cx="24" cy="21" r="3" style="fill:var(--accent-2)"/></svg>'
