"""The pages /privacy and /terms, in English and Polish, from one layout. What they promise must match cloud/src: when a time or a limit changes there, change it here."""
DATE = {"en": "29 December 2026", "pl": "29 grudnia 2026"}
# Who runs Revlock: name, address and email, for example dict(name="…", address="…", email="…", tax="NIP …"). The law wants
# them on both pages. Only the owner fills this in. While it is empty the pages say nothing about it and the build warns.
OPERATOR = None

privacy = {"en": dict(title="Privacy at Revlock", desc="What Revlock stores, for how long, who can read it and how to erase it.", h="Privacy",
lead="Your projects stay on your computer. The program sends no usage data, there are no accounts, and this site sets no cookies and has no analytics.",
parts=[
("stored", "What is stored, and for how long", "The hosted service receives something only after you start using that part of it.", [
("What", "Why", "Who can read it", "How long"),
("Project files of a team copy", "So your team has the same project", "You and the people you invite. It is encrypted on your computer", "Until you delete it"),
("Crash reports of your app: error, stack, tags, device details, recent events", "So you see what broke", "You, your team and the service. User data, request bodies, cookies, email addresses and anything named like a password are removed before storing", "90 days after the crash last happened"),
("How long pages and questions to the database take in your app", "So you see what is slow", "You, your team and the service. Values and addresses of visitors are taken out", "30 days"),
("Log lines and recordings of visits, if your app sends them", "So you see what happened before something broke", "You, your team and the service. The library hides text and pictures in recordings unless you allow them", "7 days"),
("A number for your computer, one for each connected browser, and hashes of their keys", "So the app reaches your computer", "The service. It holds no names", "Until you disconnect. A browser is disconnected after 30 days without use"),
("The name of a connected chat, such as Claude, and hashes of its keys", "So the chat can send you files", "The service", "Until you remove it, or 180 days without use"),
("Files a chat sends while your computer is off", "So they are not lost", "Only your computer can open them", "Until it is on again, at most 14 days"),
("Your email, if you left it under Pricing before that page was removed", "It was kept for one message about paid plans. There are none now, so it is no longer used", "The service", "At most 2 years from the day you left it. Ask in the form below and we erase it sooner, after we verify your request"),
("What you write in a report form", "To answer you and fix it", "The service", "1 year"),
("IP address and time of a request", "To stop abuse", "The service", "In request logs, a few days"),
]),
("app", "What passes through", "What the app on this site shows is encrypted on your computer and opened in your browser. The service passes it on and stores nothing of it. It sees your IP address, when you are connected and how much is sent.", None),
("others", "Others who take part", "The service runs on Cloudflare, which stores and carries the data for us, also outside the European Union. Cloudflare is bound by a contract with the standard clauses of the European Union. Nobody else gets it, and nothing is sold. AI tools that you connect, such as Claude Code or Codex, send what they read to their own makers, under the account you have with them.", None),
("asks", "What the program asks outside", "When it checks packages, your computer asks the public registries npm, PyPI, crates.io and the Go proxy, and the list of known holes at osv.dev. They learn names and versions of packages and your IP address, never your code. The comparison with osv.dev is off until you turn it on. It is also used when you have a package read before you install it. When you ask how well a package is looked after, deps.dev from Google learns its name. When you compare base images, the registry that holds them, such as Docker Hub, learns their names. Your cloud account, your server, GitHub, and a Slack or Discord channel are only asked when you connect them or press the button, with your own sign-in, and nothing of it passes through us.", None),
("browser", "In your browser", "The app keeps the key of the connection, your language and a few choices in your browser. It needs them to work. A thought you write while your computer is off, and the documents you choose to keep on a device, are stored in that browser and nowhere else; disconnecting removes them. If you once left your email under Pricing, this browser may still hold it with an old key; clearing the data of this site removes both. There are no cookies, so there is no banner that asks about them. Fonts and pictures come from this site, so no other company hears about your visit.", None),
("erase", "Erasing everything", "In the app, open Your computer and choose Erase what revlock.app knows. That removes the number of your computer, its browsers and its chats. A team copy and its crash reports are removed with <code>revlock cloud delete</code> in the project's folder. What is on your computer goes with the folder <code>~/.revlock</code>. Cloudflare can restore an older state of the database for up to 30 days, after that the erased data is gone there too.", None),
("rights", "Your rights", "You can ask what we hold about you, have it corrected, limited or erased, get a copy to take elsewhere, or object to its use. We answer within a month. Because there are no accounts, tell us which project number or email it is about. You can also complain to the data protection office of your country.", None),
("why", "Why we may do this", "The team copy, the connection to your computer and the chats: because the service you asked for does not work without them. IP addresses and what you write in a form: because of our interest in keeping the service safe and answering you. An email left under Pricing: because you agreed, and you can take that back at any time. You do not have to give us anything, but the part that needs it will not work. No machine makes decisions about you.", None),
("role", "Reports, times, log lines and recordings of your app", "You decide what your app sends. For what these say about people who use your app, you are responsible, and we only store it on your behalf. Tell them about it, above all when you switch on recordings.", None),
], form="Ask about your data", ph="What you want to know or have erased", say="Your question about data", send="Send", to="Where to answer", toph="An email or a link"),
"pl": dict(title="Prywatność w Revlock", desc="Co Revlock przechowuje, jak długo, kto może to przeczytać i jak to skasować.", h="Prywatność",
lead="Twoje projekty zostają na twoim komputerze. Program nie wysyła danych o używaniu, nie ma kont, a ta strona nie ustawia ciasteczek i niczego nie mierzy.",
parts=[
("stored", "Co jest przechowywane i jak długo", "Usługa w chmurze dostaje coś dopiero wtedy, gdy zaczniesz używać danej części.", [
("Co", "Po co", "Kto może przeczytać", "Jak długo"),
("Pliki projektu w kopii zespołu", "Żeby zespół miał ten sam projekt", "Ty i osoby, które zaprosisz. Szyfruje je twój komputer", "Dopóki jej nie usuniesz"),
("Raporty o błędach twojej aplikacji: błąd, stos, znaczniki, dane urządzenia, ostatnie zdarzenia", "Żeby było widać, co się zepsuło", "Ty, twój zespół i usługa. Dane użytkowników, treść żądań, ciasteczka, adresy e-mail i wszystko, co nazywa się jak hasło, znika przed zapisem", "90 dni od ostatniego wystąpienia błędu"),
("Jak długo trwają strony i pytania do bazy w twojej aplikacji", "Żeby było widać, co jest wolne", "Ty, twój zespół i usługa. Wartości i adresy gości są usuwane", "30 dni"),
("Linie dziennika i nagrania wizyt, jeśli twoja aplikacja je wysyła", "Żeby było widać, co się działo, zanim coś się zepsuło", "Ty, twój zespół i usługa. Biblioteka ukrywa w nagraniach tekst i obrazy, chyba że na nie pozwolisz", "7 dni"),
("Numer twojego komputera, numery połączonych przeglądarek i skróty ich kluczy", "Żeby aplikacja łączyła się z twoim komputerem", "Usługa. Nie ma tam nazw", "Dopóki nie rozłączysz. Przeglądarka nieużywana 30 dni rozłącza się sama"),
("Nazwa połączonego czatu, na przykład Claude, i skróty jego kluczy", "Żeby czat mógł wysyłać ci pliki", "Usługa", "Dopóki go nie usuniesz albo 180 dni bez użycia"),
("Pliki, które czat wysyła, gdy komputer jest wyłączony", "Żeby nie przepadły", "Otworzy je tylko twój komputer", "Do jego włączenia, najwyżej 14 dni"),
("Twój e-mail, jeśli zostawiłeś go w cenniku, zanim go usunęliśmy", "Miał służyć do jednej wiadomości o płatnych planach. Takich planów już nie ma, więc nikt go nie używa", "Usługa", "Najwyżej 2 lata od zapisu. Napisz w formularzu poniżej, a skasujemy go wcześniej, gdy sprawdzimy twoją prośbę"),
("To, co napiszesz w formularzu", "Żeby odpowiedzieć i naprawić", "Usługa", "1 rok"),
("Adres IP i czas żądania", "Żeby zatrzymać nadużycia", "Usługa", "W dzienniku żądań, kilka dni"),
]),
("app", "Co tylko przechodzi", "To, co pokazuje aplikacja na tej stronie, szyfruje twój komputer, a otwiera twoja przeglądarka. Usługa przekazuje to dalej i niczego z tego nie zapisuje. Widzi twój adres IP, kiedy trwa połączenie i ile danych przechodzi.", None),
("others", "Kto jeszcze bierze udział", "Usługa działa na Cloudflare, które przechowuje i przenosi dane dla nas, także poza Unią Europejską. Cloudflare wiąże umowa ze standardowymi klauzulami Unii Europejskiej. Nikt inny ich nie dostaje i nic nie jest sprzedawane. Narzędzia AI, które podłączysz, na przykład Claude Code lub Codex, wysyłają to, co czytają, do swoich twórców, w ramach konta, które u nich masz.", None),
("asks", "O co program pyta na zewnątrz", "Gdy sprawdza paczki, twój komputer pyta publiczne rejestry npm, PyPI, crates.io i proxy Go oraz listę znanych dziur osv.dev. Dowiadują się one nazw i wersji paczek oraz twojego adresu IP, nigdy kodu. Porównanie z osv.dev jest wyłączone, dopóki go nie włączysz. Działa też wtedy, gdy każesz przeczytać paczkę przed instalacją. Gdy pytasz, jak ktoś dba o paczkę, jej nazwę poznaje deps.dev od Google. Gdy porównujesz obrazy bazowe, ich nazwy poznaje rejestr, w którym leżą, na przykład Docker Hub. Twoje konto w chmurze, serwer, GitHub oraz kanał Slacka lub Discorda są pytane tylko wtedy, gdy je podłączysz albo naciśniesz przycisk, z twoim własnym logowaniem, i nic z tego nie przechodzi przez nas.", None),
("browser", "W twojej przeglądarce", "Aplikacja trzyma w przeglądarce klucz połączenia, język i kilka wyborów. Bez nich nie działa. Pomysł zapisany, gdy komputer jest wyłączony, i dokumenty, które każesz trzymać na urządzeniu, leżą w tej przeglądarce i nigdzie indziej; rozłączenie je usuwa. Jeśli kiedyś zostawiłeś e-mail w cenniku, ta przeglądarka może go jeszcze trzymać razem ze starym kluczem; znikną, gdy wyczyścisz dane tej strony. Ciasteczek nie ma, więc nie ma też okienka, które o nie pyta. Czcionki i obrazy są z tej strony, więc żadna inna firma nie dowiaduje się o twojej wizycie.", None),
("erase", "Jak skasować wszystko", "W aplikacji otwórz Twój komputer i wybierz Skasuj to, co wie revlock.app. Znika numer komputera, jego przeglądarki i czaty. Kopię zespołu i jej raporty o błędach usuwa polecenie <code>revlock cloud delete</code> w folderze projektu. To, co jest na komputerze, znika razem z folderem <code>~/.revlock</code>. Cloudflare może przywrócić starszy stan bazy najwyżej przez 30 dni, potem skasowane dane znikają także tam.", None),
("rights", "Twoje prawa", "Możesz zapytać, co o tobie mamy, poprawić to, ograniczyć, skasować, dostać kopię i zabrać ją gdzie indziej albo sprzeciwić się używaniu. Odpowiadamy w ciągu miesiąca. Kont nie ma, więc podaj numer projektu lub e-mail, którego dotyczy sprawa. Możesz też złożyć skargę do urzędu ochrony danych w swoim kraju, w Polsce do Prezesa UODO.", None),
("why", "Dlaczego nam wolno", "Kopia zespołu, połączenie z komputerem i czaty: bo usługa, o którą prosisz, bez nich nie działa. Adresy IP i to, co piszesz w formularzu: bo mamy interes w tym, żeby usługa była bezpieczna i żeby ci odpowiedzieć. E-mail zostawiony w cenniku: bo jest na to twoja zgoda, którą możesz cofnąć w każdej chwili. Nie musisz nam nic podawać, ale część, która tego potrzebuje, nie zadziała. Żadna maszyna nie podejmuje decyzji o tobie.", None),
("role", "Raporty, czasy, dzienniki i nagrania twojej aplikacji", "To ty decydujesz, co wysyła twoja aplikacja. Za to, co te dane mówią o jej użytkownikach, odpowiadasz ty, a my tylko przechowujemy je w twoim imieniu. Powiedz im o tym, zwłaszcza gdy włączasz nagrania.", None),
], form="Zapytaj o swoje dane", ph="Co chcesz wiedzieć albo skasować", say="Twoje pytanie o dane", send="Wyślij", to="Gdzie odpowiedzieć", toph="E-mail albo link")}

terms = {"en": dict(title="Terms of Revlock", desc="The rules for using Revlock, in plain words.", h="Terms",
lead="Short on purpose. By using the hosted service you agree to this. The program has its own license.",
parts=[
("use", "What you get", "The program is open source. You may use it free of charge, also for paid work, and what you may do with its code is said by its license, <a href=\"https://github.com/iwanskyy/revlock/blob/main/LICENSE\">AGPL-3.0</a>, not by these terms. The hosted service is a free preview: up to 250 MB for each project, with limits on how much can be sent at once. The agreement about it begins when you turn a part of it on and has no fixed end.", None),
("need", "What you need", "A computer with macOS, Linux or Windows, git, a current browser and the internet. Whatever is sent is encrypted on the way. No protection is perfect: programs from strangers and stolen keys stay a risk, so keep your system up to date.", None),
("money", "Money", "Everything is free. There are no paid plans and no card is asked for. Nothing you use now turns into something paid by itself.", None),
("yours", "What is yours stays yours", "Your code, issues and files belong to you. The service carries and stores them only to do what you asked for.", None),
("ai", "Work done by AI", "Revlock starts AI tools that you installed, under your own accounts and their rules. They make mistakes. We do not train AI on anything of yours. Revlock tests and shows their work, but the decision to let it in or release it is yours, and so is the result.", None),
("dont", "What is not allowed", "Do not use the service to break the law, to spread malware, to attack others or to get around its limits. We may close a project that does. We tell you why and let you take your data first, unless the law or an attack leaves no time. You must be at least 16 to use the hosted service.", None),
("rights", "Somebody else's work", "If something reachable at this address uses your work without permission, or breaks the law, tell us in the form below: what it is, where it is, why, and how to reach you. A person looks at it within 14 days, removes it if you are right, and tells both sides the reason. Whoever disagrees can write again. The same form is our contact point for authorities, in Polish and English.", None),
("trust", "No promise that it always works", "This is a preview. It may stop, change or lose a remote copy, so keep your own. As far as the law allows, we are not liable for damage that follows from its use. Rights that the law gives you, for example as a consumer, stay as they are.", None),
("complain", "Something does not work as promised", "Write to us in the form below and say what is wrong. You get an answer within 14 days. As a consumer you can ask us to put it right, and leave if we do not. This also holds for a business of one person that uses Revlock outside of its trade.", None),
("withdraw", "Changing your mind", "As a consumer you can withdraw within 14 days without a reason. One sentence in the form below is enough, and we confirm it. There is nothing to pay back, because nothing was charged.", None),
("dispute", "If we do not agree", "Polish law holds. If you are a consumer, the protection of the country you live in stays, and so does the court there. You can also get free help without a court, in Poland from the consumer ombudsman of your town, the Trade Inspection and the consumer office UOKiK.", None),
("change", "Changes and the end", "You can stop at any time, without notice and free of charge, and take everything with you or to another service: your projects are ordinary git folders. If these terms change, because the law or the service does, the new version stands here at least 14 days before it holds. If you do not agree, you can stop until then. If the hosted service ends, it is announced on this site at least 30 days ahead.", None),
], form="Write to us", ph="What it is about", say="Your message", send="Send", to="Where to answer", toph="An email or a link"),
"pl": dict(title="Regulamin Revlock", desc="Zasady używania Revlocka, prostymi słowami.", h="Regulamin",
lead="Krótki celowo. Używając usługi w chmurze, zgadzasz się na to, co niżej. Program ma własną licencję.",
parts=[
("use", "Co dostajesz", "Program jest open source. Możesz używać go za darmo, także w pracy zarobkowej, a o tym, co wolno zrobić z jego kodem, mówi jego licencja, <a href=\"https://github.com/iwanskyy/revlock/blob/main/LICENSE\">AGPL-3.0</a>, a nie ten regulamin. Usługa w chmurze to darmowa wersja próbna: do 250 MB na projekt, z limitami na to, ile można wysłać naraz. Umowa o nią zaczyna się, gdy włączysz którąś jej część, i trwa bez terminu.", None),
("need", "Czego potrzebujesz", "Komputera z macOS, Linuksem lub Windows, programu git, aktualnej przeglądarki i internetu. Wszystko, co jest wysyłane, jest po drodze szyfrowane. Żadna ochrona nie jest pełna: programy od obcych i skradzione klucze zawsze są ryzykiem, więc aktualizuj swój system.", None),
("money", "Pieniądze", "Wszystko jest darmowe. Nie ma płatnych planów i nikt nie prosi o kartę. Nic, czego używasz teraz, nie zmieni się samo w płatne.", None),
("yours", "Co twoje, zostaje twoje", "Kod, zadania i pliki należą do ciebie. Usługa przenosi je i przechowuje tylko po to, żeby zrobić to, o co prosisz.", None),
("ai", "Praca wykonana przez AI", "Revlock uruchamia narzędzia AI, które masz zainstalowane, na twoich kontach i na ich zasadach. One się mylą. Nie uczymy AI na niczym, co twoje. Revlock testuje i pokazuje ich pracę, ale decyzja, czy ją przyjąć i wydać, jest twoja, tak samo jak wynik.", None),
("dont", "Czego nie wolno", "Nie używaj usługi do łamania prawa, rozsyłania złośliwych programów, atakowania innych ani omijania limitów. Taki projekt możemy zamknąć. Najpierw mówimy dlaczego i dajemy zabrać dane, chyba że prawo albo atak nie zostawia na to czasu. Z usługi w chmurze można korzystać od 16 lat.", None),
("rights", "Cudza praca", "Jeśli coś dostępnego pod tym adresem używa twojej pracy bez zgody albo łamie prawo, napisz w formularzu niżej: co to jest, gdzie jest, dlaczego i jak się z tobą skontaktować. Człowiek sprawdza to w ciągu 14 dni, usuwa, jeśli masz rację, i podaje powód obu stronom. Kto się nie zgadza, może napisać jeszcze raz. Ten sam formularz jest punktem kontaktowym dla urzędów, po polsku i po angielsku.", None),
("trust", "Bez obietnicy, że zawsze działa", "To wersja próbna. Może się zatrzymać, zmienić albo zgubić kopię zdalną, więc trzymaj własną. W granicach prawa nie odpowiadamy za szkody wynikłe z używania. Prawa, które daje ci ustawa, na przykład jako konsumentowi, zostają bez zmian.", None),
("complain", "Reklamacja: coś nie działa tak, jak obiecane", "Napisz w formularzu niżej, co jest nie tak. Odpowiedź dostaniesz w ciągu 14 dni. Jako konsument możesz żądać naprawy, a gdy jej nie będzie, odejść. To samo dotyczy jednoosobowej firmy, która używa Revlocka poza swoim zawodem.", None),
("withdraw", "Zmiana zdania", "Jako konsument możesz odstąpić od umowy w ciągu 14 dni bez podania powodu. Wystarczy jedno zdanie w formularzu niżej, a my je potwierdzimy. Nie ma czego zwracać, bo nic nie kosztowało.", None),
("dispute", "Gdy się nie zgadzamy", "Obowiązuje prawo polskie. Jeśli jesteś konsumentem, zostaje ochrona kraju, w którym mieszkasz, i tamtejszy sąd. Bez sądu pomogą ci za darmo, w Polsce, rzecznik konsumentów w twoim mieście lub powiecie, Inspekcja Handlowa i UOKiK.", None),
("change", "Zmiany i koniec", "Możesz przestać w każdej chwili, bez okresu wypowiedzenia i bez opłat, i zabrać wszystko ze sobą lub do innej usługi: twoje projekty to zwykłe foldery git. Gdy regulamin się zmieni, bo zmienia się prawo albo usługa, nowa wersja będzie tu co najmniej 14 dni, zanim zacznie obowiązywać. Jeśli się nie zgadzasz, możesz do tego czasu przestać. Koniec usługi w chmurze ogłosimy na tej stronie co najmniej 30 dni wcześniej.", None),
], form="Napisz do nas", ph="O co chodzi", say="Twoja wiadomość", send="Wyślij", to="Gdzie odpowiedzieć", toph="E-mail albo link")}

def page(kind, lang, host):
    t, pl = (privacy if kind == "privacy" else terms)[lang], lang == "pl"
    if OPERATOR:
        o = OPERATOR
        text = ", ".join(x for x in (o["name"], o["address"], o.get("tax")) if x)
        who = ("who", "Kto prowadzi Revlock" if pl else "Who runs Revlock", text + f'. E-mail: <a href="mailto:{o["email"]}">{o["email"]}</a>.' + (("Ta osoba odpowiada też za twoje dane." if pl else "They are also responsible for your data.").join((" ", "")) if kind == "privacy" else ""), None)
        t = {**t, "parts": [who, *t["parts"]]}
    url, other = f'{"/pl" if pl else ""}/{kind}', f'{"" if pl else "/pl"}/{kind}'
    def table(rows):
        head, *rest = rows
        return '<div class="keep">' + "".join(f'<div class="kr"><h3>{r[0]}</h3><dl>' + "".join(f"<div><dt>{a}</dt><dd>{b}</dd></div>" for a, b in zip(head[1:], r[1:])) + "</dl></div>" for r in rest) + "</div>"
    body = "".join(f'<h2 id="{i}">{h}</h2>\n<p>{p}</p>\n{table(rows) if rows else ""}\n' for i, h, p, rows in t["parts"])
    nav = "".join(f'<a href="#{i}">{h}</a>' for i, h, _, _ in t["parts"]) + f'<a href="#write">{t["form"]}</a>'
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
<script src="/security.js" defer></script>
</head>
<body>
{head}
<div class="w docs">
<nav aria-label="{"Spis treści" if pl else "Contents"}">{nav}</nav>
<main>
<h1>{t["h"]}</h1>
<p>{t["lead"]}</p>
<p class="small">{"Obowiązuje od" if pl else "In force since"} {DATE[lang]}</p>
{body}<h2 id="write">{t["form"]}</h2>
<form class="report" data-about="{kind}"><label>{t["say"]}<textarea name="text" required minlength="20" maxlength="20000" rows="5" placeholder="{t["ph"]}"></textarea></label>
<label>{t["to"]}<input name="reply_to" required maxlength="254" autocomplete="email" placeholder="{t["toph"]}"></label>
<div><button class="btn k">{t["send"]}</button></div><output class="small" role="status"></output></form>
</main>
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
