"""One page in two languages. page.html holds every text as [[English||Polski]]; page.css is the design system, page.js the motion.
pages() gives {"/": bytes, "/pl": bytes}. Used by deploy.py.
around(lang, other) gives the header and footer for every other page of the site, and css() the system they share. Used by cloud/site/build.py."""
import json, pathlib, re
here = pathlib.Path(__file__).parent
NAV = [("#how", "How it works", "Jak działa"), ("#speed", "Speed", "Szybkość"), ("#agents", "Agents", "Agenci"), ("#security", "Security", "Bezpieczeństwo"), ("#list", "Features", "Funkcje"), ("#source", "Open source", "Open source"), ("/docs", "Docs", "Dokumentacja")]
TABLE = [
    ("What the app on this site shows||To, co widać w aplikacji na tej stronie", "Locked on your computer, passed on, opened in your browser. Nothing is stored on the way||Zamykane na twoim komputerze, przekazywane, otwierane w twojej przeglądarce. Po drodze nic nie zostaje", "You, in the browsers you connected||Ty, w podłączonych przeglądarkach"),
    ("Code, tasks, changes, built files||Kod, zadania, zmiany, zbudowane pliki", "Only with a team copy: encrypted first (AES-256), then sent to us or your own bucket||Tylko z kopią dla zespołu: najpierw szyfrowane (AES-256), potem wysyłane do nas albo do twojego bucketu", "You and the people you invite||Ty i zaproszone osoby"),
    ("Names and first lines of changed functions||Nazwy i pierwsze linie zmienianych funkcji", "Only with a team copy and live sharing on, encrypted the same way||Tylko z kopią dla zespołu i udostępnianiem na żywo, szyfrowane tak samo", "You and the people you invite||Ty i zaproszone osoby"),
    ("Encryption key||Klucz szyfrujący", "Stays on your computers. An invite carries it to a teammate||Zostaje na twoich komputerach. Do zespołu trafia w zaproszeniu", "You and the people you invite||Ty i zaproszone osoby"),
    ("Crash reports||Zgłoszenia awarii", "Sent by your app to our service, which groups them. Gone 90 days after the last one||Twoja aplikacja wysyła je do naszej usługi, która je grupuje. Znikają 90 dni po ostatniej awarii", "You, your team and the service. User data, cookies and anything named like a secret are dropped before storing||Ty, zespół i usługa. Dane użytkowników, ciasteczka i wszystko, co z nazwy wygląda na sekret, nie są zapisywane"),
    ("Files a chat sends you||Pliki, które przysyła czat", "Through the service to your computer. If it is off, they wait up to 14 days, locked for it||Przez usługę do twojego komputera. Gdy jest wyłączony, czekają do 14 dni, zamknięte dla niego", "You and that chat. We keep no copy we could read||Ty i ten czat. Nie trzymamy kopii, którą można by odczytać"),
    ("Tests and deploys||Testy i wdrożenia", "Run on your computer||Działają na twoim komputerze", "You||Ty"),
]
def graph(n):
    line = ["M0 150H170", "M0 150H170", "M0 150H300", "M0 150H300C340 150 350 40 392 34C420 30 424 146 452 150H560"][n]
    mark = ['', '<circle cx="170" cy="150" r="5" fill="#acdeea"/>', '<circle cx="300" cy="150" r="5" fill="#82d8b8"/>', '<circle cx="452" cy="150" r="5" fill="#82d8b8"/><text x="392" y="20" fill="#f08f86" text-anchor="middle" style="font:13px DM Mono,monospace">10 / 10</text>'][n]
    color = ["#acdeea", "#acdeea", "#acdeea", "url(#hot)"][n]
    return f'''<div class="graph" aria-hidden="true"><div class="mono"><span>[[new crashes||nowe awarie]]</span><span class="{'no' if n == 3 else ''}">{10 if n == 3 else 0}</span></div><svg viewBox="0 0 560 176">{'<defs><linearGradient id="hot" gradientUnits="userSpaceOnUse" x1="0" y1="150" x2="0" y2="40"><stop stop-color="#acdeea"/><stop offset="1" stop-color="#f08f86"/></linearGradient></defs>' if n == 3 else ''}<path d="M0 150H560M0 92H560M0 34H560" stroke="#ffffff12"/><path d="M170 20V150M452 20V150" stroke="#ffffff24" stroke-dasharray="3 5"/><path class="draw" pathLength="1" stroke-dasharray="1" d="{line}" fill="none" stroke="{color}" stroke-width="1.8"/>{mark}</svg><div class="mono"><span>v1.3.2</span><span>v1.4.0</span><span>v1.3.2</span></div></div>'''

def css():
    return re.sub(r"\n\s*", "\n", re.sub(r"/\*.*?\*/", "", (here / "page.css").read_text(), flags=re.S)).strip()

def around(lang, other):
    """`other` is the same page in the other language, or None when there is none."""
    b = pages()["/pl" if lang == "pl" else "/"].decode()
    got = [re.search(rf"<{t}>.*?</{t}>", b, re.S)[0].replace('href="#', f'href="/{"pl" if lang == "pl" else ""}#') for t in ("header", "footer")]
    link = r'<a (?:class="[^"]*" )?href="[^"]*"(?: hreflang="\w+")? lang="\w+">[^<]*</a>'
    return [re.sub(link, (lambda m: re.sub(r'href="[^"]*"', f'href="{other}"', m[0])) if other else "", x) for x in got]

def data(html, lang, path):
    """What search engines read about the program and the questions, taken from the page itself."""
    text = lambda x: " ".join(re.sub(r"<a [^>]*>.*?</a>|<[^>]+>", " ", x, flags=re.S).split())
    said = re.search(r'<meta name="description" content="([^"]*)"', html)[1]
    asked = re.findall(r'<details class="qa"><summary>(.*?)</summary><p>(.*?)</p></details>', html, re.S)
    graph = [{"@type": "SoftwareApplication", "name": "Revlock", "url": "https://revlock.app" + path, "description": said, "inLanguage": lang,
              "applicationCategory": "DeveloperApplication", "operatingSystem": "macOS, Linux, Windows", "offers": {"@type": "Offer", "price": "0", "priceCurrency": "USD"},
              "license": "https://www.gnu.org/licenses/agpl-3.0.html"},
             {"@type": "FAQPage", "inLanguage": lang, "mainEntity": [{"@type": "Question", "name": text(q), "acceptedAnswer": {"@type": "Answer", "text": text(a)}} for q, a in asked]}]
    return '<script type="application/ld+json">' + json.dumps({"@context": "https://schema.org", "@graph": graph}, ensure_ascii=False).replace("<", "\\u003c") + "</script>\n</head>"

def pages():
    b = (here / "page.html").read_text()
    row = lambda r: f'<tr><th scope="row">[[{r[0]}]]</th><td data-l="[[Where it goes||Dokąd]]">[[{r[1]}]]</td><td data-l="[[Who can read it||Kto odczyta]]">[[{r[2]}]]</td></tr>'
    parts = {"css": css(), "js": (here / "page.js").read_text(), "table": "".join(map(row, TABLE)),
             "nav": "".join(f'<a href="{u}">[[{en}||{pl}]]</a>' for u, en, pl in NAV),
             "arrow": '<svg width="16" height="16" stroke="currentColor" fill="none" stroke-width="1.5" aria-hidden="true"><path d="M2 8h12m-5-5 5 5-5 5"/></svg>',
             **{f"g{i}": graph(i) for i in range(4)}}
    for k, v in parts.items():
        assert "{{" + k + "}}" in b, k
        b = b.replace("{{" + k + "}}", v)
    assert "{{" not in b
    out = {}
    for i, path in enumerate(("/", "/pl")):
        one = re.sub(r"\[\[(.*?)\|\|(.*?)\]\]", lambda m: m[i + 1], b, flags=re.S)
        out[path] = one.replace("</head>", data(one, ("en", "pl")[i], path), 1).encode()
        assert b"||" not in re.sub(rb"<script>.*?</script>", b"", out[path], flags=re.S), "an unfinished [[..||..]]"
    return out
