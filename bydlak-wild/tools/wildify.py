"""Adds the wild layer to the copied original screens. Safe to run twice: each step checks first.
   python3 tools/wildify.py            (from bydlak-wild/)"""
import re, glob, sys, os
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from parts import DEFS, FOREST, CROWN, mark, zubr

def once(s, needle, old, new, count=1):
    if needle in s: return s
    if old not in s: print('  missing:', old[:70]); return s
    return s.replace(old, new, count)

def common(s):
    s = once(s, 'wild.css', '<link rel="stylesheet" href="../tokens.css">',
             '<link rel="stylesheet" href="../tokens.css">\n<link rel="stylesheet" href="../wild.css">\n<script src="../wild.js" defer></script>')
    s = once(s, 'id="bydlak-mark"', '<body>\n', '<body>\n' + DEFS + '\n')
    s = re.sub(r'<img src="\.\./assets/bison\.svg" alt="" style="width: (\d+)px; height: \1px;?([^"]*)">',
               lambda m: mark(m.group(1), f' style="{m.group(2).strip()}"' if m.group(2).strip() else ''), s)
    s = once(s, 'class="campfire"', '</header>', '</header>\n  <div class="campfire" aria-hidden="true"></div>')
    s = s.replace('<span style="font-size: 13px">↳ R1–R3 lifecycle checks</span>',
                  f'<span style="display: flex; align-items: center; gap: 7px; font-size: 13px" title="Sub-agent, grazing">{zubr("herd-zubr", " data-spark")}R1–R3 lifecycle checks</span>')
    s = re.sub(r'(<button type="button" )(aria-pressed="(?:true|false)"[^>]*>)(Inspect|Approve|Run)</button>',
               lambda m: f'{m.group(1)}data-mode="{m.group(3).lower()}" {m.group(2)}{m.group(3)}</button>' if 'data-mode' not in m.group(0) else m.group(0), s)
    s = s.replace('<button type="button" aria-label="Send" style', '<button type="button" data-send aria-label="Send" style')
    s = once(s, 'flow.js', '<script src="../wild.js" defer></script>', '<script src="../wild.js" defer></script>\n<script src="../flow.js" defer></script>')
    # the active tab and the composer keep their names across screens, so they glide instead of blink
    s = re.sub(r'<span (style="display: flex; align-items: center; gap: 8px; padding: 0 6px 0 14px; height: 46px; background: var\(--surface\); border-bottom: 2px solid var\(--accent\))',
               r'<span data-vt="tab" \1', s, count=1) if 'data-vt="tab"' not in s else s
    if 'data-vt="composer"' not in s and 'bydlak themes' not in s:   # Appearance's preview has brackets too
        s = re.sub(r'<div (style="[^"]*">\s*\n\s*<span aria-hidden="true" style="position: absolute; top: -1px; left: -1px)', r'<div data-vt="composer" \1', s, count=1)
    return s

def new_session(s):
    old = re.search(r'<svg class="mark" width="60"[^>]*><use href="#bydlak-mark"/></svg>', s)
    if old:
        s = s.replace(old.group(0), f'''<div class="king-wrap">
          <span class="stamp">♛ king of the wilderness</span>
          <button type="button" class="king" data-king aria-label="The żubr, king of the wilderness. Click to say hello.">{zubr()}</button>{CROWN}
        </div>''')
    s = s.replace('margin: 22px 0 0; font-family: \'Rubik Mono One\'', 'margin: 10px 0 0; font-family: \'Rubik Mono One\'')
    s = once(s, 'class="groove"', '<h1 style=', '<h1 class="groove" style=')
    s = once(s, 'class="forest"', '      </div>\n    </main>', '      </div>\n      ' + FOREST + '\n    </main>')
    s = s.replace('font-size: 11px; color: var(--accent)"><span style="width: 7px; height: 7px; border-radius: 50%; background: var(--accent)"></span>LIVE · 2/7 done</span>',
                  'font-size: 11px; color: var(--accent)"><span class="ember" data-spark style="width: 7px; height: 7px; border-radius: 50%; background: var(--accent)"></span>LIVE · 2/7 done <span class="hooves" title="2 done, 1 running, 4 waiting"><i class="done"></i><i class="done"></i><i class="now"></i><i></i><i></i><i></i><i></i></span></span>')
    n = [0]
    def landed(m):
        n[0] += 1; return f'<a data-land="{n[0]}" {m.group(1)}'
    if 'data-land' not in s:
        s = re.sub(r'<a (href="[^"]*" style="display: flex; flex-direction: column; gap: 6px; padding: 14px 16px)', landed, s)
    return s

PER = {'new-session': new_session}
for f in sorted(glob.glob('screens/*.html')):
    name = os.path.basename(f)[:-5]
    s = open(f).read(); s = common(s)
    if name in PER: s = PER[name](s)
    open(f, 'w').write(s); print('wild:', name)
