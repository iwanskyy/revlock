# A program with holes on purpose, for the test of the shield. It listens on this computer only.
import json, os, sqlite3, subprocess, sys, urllib.parse, urllib.request
from wsgiref.simple_server import make_server, WSGIRequestHandler

sys.path.insert(0, os.environ["SHIELD"])
import revlock_shield

HERE = os.path.dirname(os.path.abspath(__file__))


def app(env, start):
    n = dict(urllib.parse.parse_qsl(env["QUERY_STRING"])).get("n", "")
    p, code = env["PATH_INFO"], "200 OK"
    try:
        db = sqlite3.connect(":memory:")
        db.executescript("create table u(n text); insert into u values('ana')")
        if p == "/sql":
            o = json.dumps(db.execute("select n from u where n='%s'" % n).fetchall())
        elif p == "/order":
            o = json.dumps(db.execute("select n from u order by " + n).fetchall())
        elif p == "/safe":
            o = json.dumps(db.execute("select n from u where n=?", (n,)).fetchall())
        elif p == "/body":
            b = json.loads(env["wsgi.input"].read(int(env["CONTENT_LENGTH"])))
            o = json.dumps(db.execute("select n from u where n='%s'" % b["n"]).fetchall())
        elif p == "/cmd":
            o = subprocess.check_output("echo " + n, shell=True).decode()
        elif p == "/file":
            o = open(os.path.join(HERE, "pub", n)).read()
        elif p == "/url":
            urllib.request.urlopen(n, timeout=1)
            o = "went"
        else:
            o = "ok"
    except revlock_shield.Stopped as e:
        code, o = "403 Forbidden", str(e)
    except Exception as e:
        code, o = "500 Error", str(e)
    start(code, [("Content-Type", "text/plain")])
    return [o.encode()]


class Quiet(WSGIRequestHandler):
    def log_message(self, *a):
        pass


s = make_server("127.0.0.1", 0, revlock_shield.protect(app), handler_class=Quiet)
print("up %d" % s.server_port, flush=True)
s.serve_forever()
