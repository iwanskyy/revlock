# Builds the site into ../public. The landing page, and the header, footer and design system all pages share, live in ../landing.
# Usage: python3 build.py HOST VERSION
import importlib.util,os,pathlib,re,shutil,sys
sys.dont_write_bytecode=True
SRC=pathlib.Path(__file__).resolve().parent
spec=importlib.util.spec_from_file_location("landing",SRC.parent/"landing/build.py")
landing=importlib.util.module_from_spec(spec); spec.loader.exec_module(landing)
import legal
legal.around=landing.around
HOST=sys.argv[1]
VERSION=sys.argv[2] if len(sys.argv)>2 else "v0.0.0"
OUT=SRC.parent/"public"
def framed(html):
    head,foot=landing.around("en",None)
    return html.replace("__HEADER__",head).replace("__FOOTER__",foot).replace("__HOST__",HOST)
def put(a,b):
    # Plain read and write: system copies fail on files that iCloud has moved off the disk.
    b=pathlib.Path(b); b.unlink(missing_ok=True); b.write_bytes(pathlib.Path(a).read_bytes())
DEMO=bool(os.environ.get("DEMO")) # sample data, only for looking at the interface while working on it
if not DEMO: shutil.rmtree(OUT/"demo",ignore_errors=True)
shutil.copytree(SRC,OUT,ignore=shutil.ignore_patterns("build.py","legal.py","wrangler.jsonc","__pycache__",*([] if DEMO else ["demo"])),dirs_exist_ok=True,copy_function=put)
UI=SRC.parent.parent/"internal/daemon/ui"
shutil.copytree(UI/"f",OUT/"f",dirs_exist_ok=True,copy_function=put)
for n in ("app.js","now.js","review.js","point.js","why.js","motion.js","lang.js","pl.js","add.js","choose.js","panes.js","screens.js","safety.js","relay.js","goals.js","routines.js","results.js","live.js","visit.js","plan.js","desk.js","checkup.js","night.js","effects.js","data.js","paint.js","visual.js","logo.svg"):
    for d in ("app",*(["demo"] if DEMO else [])): put(UI/n,OUT/d/n)
# The app shares the site's font files.
for d in ("app",*(["demo"] if DEMO else [])): (OUT/d/"app.css").write_text((UI/"app.css").read_text().replace("url(f/","url(/f/"))
(OUT/"app/index.html").write_text((SRC/"app/index.html").read_text().replace("__VERSION__",VERSION))
import datetime,subprocess
def day(n):
    """When the page last changed: today while it is being changed, else the day of its last commit."""
    git=lambda *a: subprocess.run(["git",*a,"--",str(SRC/n)],cwd=SRC,capture_output=True,text=True).stdout.strip()
    d=datetime.date.today() if git("status","--porcelain") else datetime.date.fromisoformat(git("log","-1","--format=%cs") or str(datetime.date.today()))
    return f"{d.day} {d:%B %Y}"
for n in ("install.sh","install.ps1"): (OUT/n).write_text((SRC/n).read_text().replace("__HOST__",HOST))
for n in ("docs.html","security.html","compare.html"): (OUT/n).write_text(legal.dress(framed((SRC/n).read_text()),day(n)))
(OUT/".well-known").mkdir(exist_ok=True)
(OUT/".well-known/security.txt").write_text(f"Contact: https://{HOST}/security\nExpires: {(datetime.date.today()+datetime.timedelta(days=360)).isoformat()}T00:00:00Z\nPreferred-Languages: en, pl\nCanonical: https://{HOST}/.well-known/security.txt\nPolicy: https://{HOST}/security\n")
put(SRC.parent.parent/"internal/notices/notices.txt",OUT/"licenses.txt")
(OUT/"pl").mkdir(exist_ok=True)
for k in ("privacy","terms"): (OUT/f"{k}.html").write_text(legal.dress(legal.page(k,"en",HOST),"")); (OUT/f"pl/{k}.html").write_text(legal.dress(legal.page(k,"pl",HOST),""))
def pair(p): # the same page in the other language, for search engines
    en={"/pl":"/"}.get(p,p.removeprefix("/pl"))
    if en not in ("/","/privacy","/terms"): return ""
    return "".join(f'<xhtml:link rel="alternate" hreflang="{l}" href="https://{HOST}{u}"/>' for l,u in (("en",en),("pl","/pl" if en=="/" else "/pl"+en)))
(OUT/"sitemap.xml").write_text('<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">\n'+"".join(f"<url><loc>https://{HOST}{p}</loc>{pair(p)}</url>\n" for p in ("/","/pl","/docs","/security","/compare","/privacy","/terms","/pl/privacy","/pl/terms"))+"</urlset>\n")
(OUT/"robots.txt").write_text(f"User-agent: *\nDisallow: /api/\nDisallow: /oauth/\nSitemap: https://{HOST}/sitemap.xml\n")
(OUT/"404.html").write_text(framed((SRC/"404.html").read_text()))
(OUT/"site.css").write_text(landing.css()+"\n"+(SRC/"site.css").read_text())
# On the main address the worker "revlock-landing" answers for these two. Here they serve the workers.dev one, with the script in a file.
put(SRC.parent/"landing/page.js",OUT/"landing.js")
for n,b in zip(("index","pl"),landing.pages().values()): (OUT/f"{n}.html").write_text(re.sub(r"<script>.*?</script>",'<script src="/landing.js"></script>',b.decode(),flags=re.S))
if DEMO: (OUT/"_headers").write_text((SRC/"_headers").read_text().replace("frame-ancestors 'none'","frame-ancestors 'self'").replace("X-Frame-Options: DENY","X-Frame-Options: SAMEORIGIN"))
# SITE=1: only the pages, as they stand at the public address. Without it the app is there too, for a server of your own.
if os.environ.get("SITE"):
    shutil.rmtree(OUT/"app",ignore_errors=True)
    # Links from before the program moved to GitHub, among them those of installers people still have.
    (OUT/"_redirects").write_text("/dl/* https://github.com/iwanskyy/revlock/releases/latest/download/:splat 302\n/app/* /docs#ui 302\n/app /docs#ui 302\n")
else: (OUT/"_redirects").unlink(missing_ok=True)
