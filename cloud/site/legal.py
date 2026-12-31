"""The pages /privacy and /terms, in English and Polish, from one layout. Revlock runs on people's own computers and nothing is hosted for them. When that changes, change it here."""
DATE = {"en": "31 December 2026", "pl": "31 grudnia 2026"}
GH = "https://github.com/iwanskyy/revlock"
LICENSE = f'<a href="{GH}/blob/main/LICENSE">AGPL-3.0</a>'
CONTACT = {"en": f'Write to us <a href="{GH}/issues">on GitHub</a>. For something private, use <a href="{GH}/security/advisories/new">a report that only we see</a>.',
           "pl": f'Napisz do nas <a href="{GH}/issues">na GitHubie</a>. Sprawę prywatną wyślij <a href="{GH}/security/advisories/new">zgłoszeniem, które widzimy tylko my</a>.'}

privacy = {"en": dict(title="Privacy at Revlock", desc="Revlock runs on your computer. What leaves it, and when.", h="Privacy",
lead="Revlock runs on your computer and your projects stay there. We have no server for them, no accounts and no usage data.",
parts=[
("program", "The program", "Projects, tasks, results and keys are kept on your computer, in the folders of your projects and in <code>~/.revlock</code>. We get none of it. To erase it, delete those folders."),
("asks", "What the program asks outside", "When it checks packages, your computer asks the public registries npm, PyPI, crates.io and the Go proxy, and the list of known holes at osv.dev. They learn names and versions of packages and your IP address, never your code. The comparison with osv.dev is off until you turn it on. It is also used when you have a package read before you install it. When you ask how well a package is looked after, deps.dev from Google learns its name. When you compare base images, the registry that holds them, such as Docker Hub, learns their names. Your cloud account, your server, GitHub, and a Slack or Discord channel are only asked when you connect them or press the button, with your own sign-in, and nothing of it passes through us."),
("others", "What you connect yourself", "AI tools such as Claude Code or Codex send what they read to their own makers, under the account you have with them. A copy for your team goes, encrypted, to a bucket or server of your own. You choose whether and where."),
("site", "This site", "These are pages to read. They set no cookies, ask for nothing and load nothing from other companies. Cloudflare delivers them for us, also from outside the European Union, and sees your IP address and the time of the visit to do that and to stop attacks. We rely on our interest in a site that works and is safe."),
("download", "Downloads and contact", "The program is downloaded from GitHub, and questions are asked there. GitHub then sees your IP address and what you write, under its own privacy policy. What you write in a public issue can be read by everybody."),
("before", "If you used a version up to 0.14", "Those versions could use a service of ours for team copies, crash reports, chats and the app in the browser. It is closed. We do not use what was left there. If you want yours erased or a copy of it, write to us."),
("rights", "Your rights", "You can ask what we hold about you, have it corrected, limited or erased, get a copy, or object to its use. We answer within a month. You can also complain to the data protection office of your country."),
("contact", "Contact", CONTACT["en"]),
]),
"pl": dict(title="Prywatność w Revlocku", desc="Revlock działa na twoim komputerze. Co z niego wychodzi i kiedy.", h="Prywatność",
lead="Revlock działa na twoim komputerze i tam zostają twoje projekty. Nie mamy na nie serwera, nie ma kont ani zbierania danych o używaniu.",
parts=[
("program", "Program", "Projekty, zadania, wyniki i klucze są na twoim komputerze, w folderach projektów i w <code>~/.revlock</code>. Do nas nic z tego nie trafia. Żeby to skasować, usuń te foldery."),
("asks", "O co program pyta na zewnątrz", "Gdy sprawdza paczki, twój komputer pyta publiczne rejestry npm, PyPI, crates.io i proxy Go oraz listę znanych dziur osv.dev. Dowiadują się one nazw i wersji paczek oraz twojego adresu IP, nigdy kodu. Porównanie z osv.dev jest wyłączone, dopóki go nie włączysz. Działa też wtedy, gdy każesz przeczytać paczkę przed instalacją. Gdy pytasz, jak ktoś dba o paczkę, jej nazwę poznaje deps.dev od Google. Gdy porównujesz obrazy bazowe, ich nazwy poznaje rejestr, w którym leżą, na przykład Docker Hub. Twoje konto w chmurze, serwer, GitHub oraz kanał Slacka lub Discorda są pytane tylko wtedy, gdy je podłączysz albo naciśniesz przycisk, z twoim własnym logowaniem, i nic z tego nie przechodzi przez nas."),
("others", "Co podłączasz samodzielnie", "Narzędzia AI, na przykład Claude Code lub Codex, wysyłają to, co czytają, do swoich twórców, w ramach konta, które u nich masz. Kopia dla zespołu trafia zaszyfrowana do twojego bucketu albo serwera. To ty decydujesz, czy i dokąd."),
("site", "Ta strona", "To strony do czytania. Nie używają ciasteczek, o nic nie proszą i nie ładują niczego od innych firm. Dostarcza je dla nas Cloudflare, także spoza Unii Europejskiej, i widzi przy tym twój adres IP i czas wizyty, żeby wyświetlić stronę i zatrzymać ataki. Podstawą jest nasz interes w tym, żeby strona działała i była bezpieczna."),
("download", "Pobieranie i kontakt", "Program pobiera się z GitHuba i tam zadaje się pytania. GitHub widzi wtedy twój adres IP i to, co napiszesz, według własnej polityki prywatności. Publiczne zgłoszenie może przeczytać każdy."),
("before", "Jeśli używasz wersji do 0.14", "Te wersje mogły korzystać z naszej usługi: kopii zespołu, zgłoszeń awarii, czatów i aplikacji w przeglądarce. Usługa jest zamknięta. Nie używamy tego, co tam zostało. Jeśli chcesz, żebyśmy skasowali twoje dane albo wydali ich kopię, napisz do nas."),
("rights", "Twoje prawa", "Możesz zapytać, co o tobie mamy, poprawić to, ograniczyć, skasować, dostać kopię albo sprzeciwić się używaniu. Odpowiadamy w ciągu miesiąca. Możesz też złożyć skargę do urzędu ochrony danych w swoim kraju, w Polsce do Prezesa UODO."),
("contact", "Kontakt", CONTACT["pl"]),
])}

terms = {"en": dict(title="Terms of Revlock", desc="The rules for using Revlock, in plain words.", h="Terms",
lead="Revlock is a free, open source program that you run yourself.",
parts=[
("use", "What you may do", f"You may use Revlock free of charge, also at work, and read, change and share its code. The rules for that are its license, {LICENSE}. Nothing on this page takes away from it."),
("yours", "What is yours stays yours", "What you make with Revlock belongs to you. The license covers the code of Revlock, not your projects."),
("ai", "Work done by AI", "Revlock starts AI tools that you installed, under your own accounts and their rules. They make mistakes. Revlock tests and shows their work, but the decision to let it in or release it is yours, and so is the result."),
("trust", "No promise that it always works", "Revlock is new and comes as it is. Keep a second copy of anything you cannot lose. As far as the law allows, we are not liable for damage that follows from its use. Rights that the law gives you stay as they are."),
("name", "The name", f'The license covers the code, not the name Revlock and its logo. <a href="{GH}/blob/main/TRADEMARK.md">What you may do with them</a>.'),
("contact", "Contact", CONTACT["en"] + " Do so too if something here uses your work without permission."),
]),
"pl": dict(title="Regulamin Revlock", desc="Zasady używania Revlocka, prostymi słowami.", h="Regulamin",
lead="Revlock to darmowy program open source, który uruchamiasz u siebie.",
parts=[
("use", "Co wolno", f"Możesz używać Revlocka za darmo, także w pracy, oraz czytać, zmieniać i udostępniać jego kod. Zasady określa licencja {LICENSE}. Nic na tej stronie jej nie ogranicza."),
("yours", "Co twoje, zostaje twoje", "To, co zrobisz z Revlockiem, należy do ciebie. Licencja dotyczy kodu Revlocka, a nie twoich projektów."),
("ai", "Praca wykonana przez AI", "Revlock uruchamia narzędzia AI, które masz zainstalowane, na twoich kontach i na ich zasadach. One się mylą. Revlock testuje i pokazuje ich pracę, ale decyzja, czy ją przyjąć i wydać, jest twoja, tak samo jak wynik."),
("trust", "Bez obietnicy, że zawsze działa", "Revlock jest nowy i dostajesz go takim, jaki jest. Trzymaj drugą kopię wszystkiego, czego nie możesz stracić. W granicach prawa nie odpowiadamy za szkody wynikłe z używania. Prawa, które daje ci ustawa, zostają bez zmian."),
("name", "Nazwa", f'Licencja obejmuje kod, a nie nazwę Revlock i logo. <a href="{GH}/blob/main/TRADEMARK.md">Co wolno z nimi robić (EN)</a>.'),
("contact", "Kontakt", CONTACT["pl"] + " Napisz też, jeśli coś tutaj używa twojej pracy bez zgody."),
])}

def page(kind, lang, host):
    t, pl = (privacy if kind == "privacy" else terms)[lang], lang == "pl"
    url, other = f'{"/pl" if pl else ""}/{kind}', f'{"" if pl else "/pl"}/{kind}'
    body = "".join(f'<h2 id="{i}">{h}</h2>\n<p>{p}</p>\n' for i, h, p in t["parts"])
    nav = "".join(f'<a href="#{i}">{h}</a>' for i, h, _ in t["parts"])
    head, foot = around(lang, other)
    return f'''<!doctype html>
<html lang="{lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{t["title"]}</title>
<link rel="canonical" href="https://{host}{url}">
<link rel="alternate" hreflang="{lang}" href="https://{host}{url}">
<link rel="alternate" hreflang="{"en" if pl else "pl"}" href="https://{host}{other}">
<meta name="description" content="{t["desc"]}">
<meta name="theme-color" content="#000000">
<link rel="icon" href="/favicon.ico" sizes="32x32">
<link rel="icon" href="/icon.svg" type="image/svg+xml">
<link rel="apple-touch-icon" href="/apple-touch-icon.png">
<link rel="stylesheet" href="/site.css">
</head>
<body>
{head}
<div class="w docs">
<nav aria-label="{"Spis treści" if pl else "Contents"}">{nav}</nav>
<main>
<h1>{t["h"]}</h1>
<p>{t["lead"]}</p>
<p class="small">{"Obowiązuje od" if pl else "In force since"} {DATE[lang]}</p>
{body}</main>
</div>
{foot}
</body>
</html>
'''

def dress(html, day):
    """What every long page gets: a way past the menu for the keyboard, the date it changed, and docs.js."""
    pl = '<html lang="pl"' in html
    html = html.replace("<body>", f'<body id="top">\n<a class="skip" href="#main">{"Przejdź do treści" if pl else "Skip to content"}</a>', 1).replace("<main>", '<main id="main" tabindex="-1">', 1)
    if day: html = html.replace("</h1>", f'</h1>\n<p class="small">Updated {day}</p>', 1)
    assert 'class="skip"' in html and 'id="main"' in html
    return html.replace("</head>", '<script src="/docs.js" type="module"></script>\n</head>', 1)
