#!/usr/bin/env python3
"""Teaches the judge of internal/scan from CredData (https://github.com/Samsung/CredData).

1. REVLOCK_MEASURE_RAW=1 REVLOCK_MEASURE=CredData/data REVLOCK_MEASURE_OUT=raw.jsonl go test ./internal/scan -run TestMeasure
2. scripts/judge.py raw.jsonl CredData internal/scan/rules/judge.bin        needs numpy, scipy, scikit-learn and torch

The judge has two parts. Trees look at the shape of a value and throw out what is clearly nothing. A small net looks at the
words around the rest. The numbers this prints come from projects neither of them had seen: the set is cut in five by
project, and each part is judged by what learned from the other four. The file it writes learned from all of them."""
import sys, json, csv, glob, collections, struct, os, time
import numpy as np, scipy.sparse as sp
from sklearn.ensemble import HistGradientBoostingClassifier
import torch, torch.nn as nn, torch.nn.functional as Fn

raw, base, out = sys.argv[1:4]
SLOTS, PASS, FOLDS = 1 << 15, 0.01, 5
t0 = time.time()
say = lambda *a: print(f"[{time.time()-t0:4.0f} s]", *a, flush=True)
# Public by nature: they name something and open nothing.
ids = {"UUID", "Nonce", "Salt", "AWS Identifier", "AWS S3 Bucket", "Firebase Domain", "Tencent WeChat API App ID"}

# --- what people said about each place ---
said = collections.defaultdict(lambda: collections.defaultdict(list))
for f in glob.glob(base + "/meta/*.csv"):
    for r in csv.DictReader(open(f)):
        if os.path.exists(os.path.join(base, r["FilePath"])):
            said[r["FilePath"]][(int(r["LineStart"]), int(r["LineEnd"]))].append((r["GroundTruth"], r["Category"], int(r["ValueStart"] or -1), int(r["ValueEnd"] or -1)))
real = lambda c: not set(c.split(":")) <= ids
kind, where, byfile = [], [], collections.defaultdict(list)
for p, d in said.items():
    for (s, e), gs in d.items():
        true = [c for g, c, *_ in gs if g == "T"]
        k = 2 if any(map(real, true)) else 1 if true else -2 if any(g == "X" for g, *_ in gs) else 0
        byfile[p].append((s, e, k, len(kind), gs)); kind.append(k); where.append(p.split("/")[1])
kind = np.array(kind)

# --- what the scanner saw there: 2 a leak, 1 only an identifier, 0 looked at and no leak, -1 nobody looked, -2 unclear ---
n = sum(1 for _ in open(raw, "rb"))
X = None; y = np.zeros(n, np.int8); own = np.full(n, -1); proj = np.zeros(n, int); names = {}; ptr, ind = [0], []
for i, line in enumerate(open(raw)):
    p, a, b, ca, cb, _, f, w = json.loads(line)
    if X is None: X = np.zeros((n, len(f)), np.float32)
    X[i] = f; w = set(w); ind.append(np.fromiter(w, np.int32, len(w))); ptr.append(ptr[-1] + len(w))
    proj[i] = names.setdefault(p.split("/")[1], len(names))
    best, unclear = -1, False
    for s, e, k, j, gs in byfile.get(p, ()):
        if a > e or b < s: continue
        if k == 2 and not any(g == "T" and real(c) and (vs < 0 or s != a or (vs < cb + 3 and (ve < 0 or ve > ca - 3))) for g, c, vs, ve in gs):
            k = -2  # another value of the same line
        unclear |= k == -2
        if own[i] < 0 or k > best: own[i] = j
        best = max(best, k)
    y[i] = -2 if best < 0 and unclear else best
ind = np.concatenate(ind); ptr = np.array(ptr)
pproj = np.array([names.get(x, -1) for x in where])
say(X.shape, "places people marked", len(kind), "real", (kind == 2).sum(), "seen by the scanner", len(set(own[(y == 2)])))

# No project may drown out the others.
weight = np.where(y == -1, 0.5, 1.0); weight[(y == 1) | (y == -2)] = 0
for g, cap in ((y == 2, 150), ((y == 0) | (y == -1), 300)):
    c = np.bincount(proj[g], weight[g], len(names)); weight[g] *= np.minimum(1, cap / np.maximum(c, 1e-9))[proj[g]]
fold = np.random.default_rng(1).permutation(len(names))[proj] % FOLDS
yes, use = y == 2, weight > 0

# --- the trees ---
# Most places are plainly nothing. A first, small set of trees finds those that are not so plain, and the real one learns
# from all of them and from a share of the rest, which then counts for more.
rng = np.random.default_rng(3)
def grow(rows, w, **more):
    return HistGradientBoostingClassifier(**{**dict(max_iter=260, learning_rate=0.07, max_leaf_nodes=24, min_samples_leaf=25, l2_regularization=3, max_features=0.3, early_stopping=False, random_state=7), **more}).fit(X[rows], yes[rows], sample_weight=w)
def odds_of(m, rows): return np.concatenate([m.decision_function(X[r]) for r in np.array_split(rows, len(rows) // 60000 + 1)])
def trees(rows):
    marked, rest = rows[y[rows] >= 0], rows[y[rows] == -1]
    some = rng.random(len(rest)) < .1
    r = np.concatenate([marked, rest[some]]); w = weight[r] * np.where(y[r] == -1, 10, 1)
    first = odds_of(grow(r, w, max_iter=60, learning_rate=.15), rest)
    near = first >= np.quantile(first, .85); far = ~near & (rng.random(len(rest)) < .1)
    r = np.concatenate([marked, rest[near], rest[far]]); w = np.concatenate([weight[marked], weight[rest[near]], 10 * weight[rest[far]]])
    return grow(r, w)
quick = np.zeros(n)
for k in range(FOLDS):
    there = np.where(fold == k)[0]; quick[there] = odds_of(trees(np.where(use & (fold != k))[0]), there); say("part", k + 1)
say("trees done")
limit = np.log(PASS / (1 - PASS))
through = np.where(quick >= limit)[0]
say("let through", len(through), "of", n, "with", round((yes[through].sum()) / yes.sum(), 4), "of the leaks")

# --- the net ---
mean, spread = X[through].mean(0), X[through].std(0) + 1e-3
near = lambda rows: torch.tensor(np.clip((X[rows] - mean) / spread, -4, 4))
Xt = near(through); at = np.full(n, -1); at[through] = np.arange(len(through))
D, H, H2 = 24, 64, 32
class Net(nn.Module):
    def __init__(s):
        super().__init__()
        s.e, s.l = nn.EmbeddingBag(SLOTS, D, mode="sum"), nn.EmbeddingBag(SLOTS, 1, mode="sum")
        nn.init.normal_(s.e.weight, 0, .02); nn.init.zeros_(s.l.weight)
        s.a, s.b, s.c, s.o = nn.Linear(X.shape[1], H), nn.Linear(D, H), nn.Linear(H, H2), nn.Linear(H2, 1)
        s.dr, s.de = nn.Dropout(.3), nn.Dropout(.2)
    def forward(s, x, i, off):
        many = torch.diff(off, append=torch.tensor([len(i)])).clamp(min=1).sqrt()[:, None]
        z = torch.relu(s.a(s.dr(x)) + s.b(s.de(s.e(i, off) / many)))
        return s.o(torch.relu(s.c(s.dr(z))))[:, 0] + s.l(i, off)[:, 0] / many[:, 0]
def bags(rows, drop=0.):
    a, b = ptr[rows], ptr[rows + 1]
    i = torch.tensor(np.concatenate([ind[u:v] for u, v in zip(a, b)]).astype(np.int64)); off = torch.tensor(np.concatenate([[0], np.cumsum(b - a)[:-1]]))
    if not drop: return i, off
    keep = torch.rand(len(i)) >= drop; c = torch.cumsum(keep, 0)
    return i[keep], torch.where(off > 0, c[(off - 1).clamp(min=0)], torch.zeros_like(off))
def learn(rows, rounds=3, size=512):
    torch.manual_seed(1); rng = np.random.default_rng(1); net = Net()
    words = [net.e.weight, net.l.weight]; other = [p for q in (net.a, net.b, net.c, net.o) for p in q.parameters()]
    opt = torch.optim.AdamW([{"params": words, "weight_decay": .02}, {"params": other, "weight_decay": .01}], lr=2e-3)
    steps = rounds * (len(rows) // size); plan = torch.optim.lr_scheduler.OneCycleLR(opt, 2.5e-3, total_steps=steps + 1)
    t, w = torch.tensor(yes.astype(np.float32)) * .97 + .015, torch.tensor((weight / weight[rows].mean()).astype(np.float32))
    for _ in range(rounds):
        o = rng.permutation(rows)
        for a in range(0, len(o) - size, size):
            p = o[a:a + size]; loss = (Fn.binary_cross_entropy_with_logits(net(Xt[at[p]], *bags(p, .15)), t[p], reduction="none") * w[p]).mean()
            opt.zero_grad(); loss.backward(); opt.step(); plan.step()
    seen = torch.zeros(SLOTS, dtype=bool); seen[torch.tensor(np.unique(np.concatenate([ind[ptr[r]:ptr[r + 1]] for r in rows])).astype(np.int64))] = True
    with torch.no_grad(): net.e.weight[~seen] = 0; net.l.weight[~seen] = 0  # words it never met say nothing
    return net.eval()
def ask(net, rows):
    with torch.no_grad(): return np.concatenate([net(Xt[at[p]], *bags(p)).numpy() for p in np.array_split(rows, len(rows) // 4096 + 1)])
usable = through[use[through]]
final = quick.copy(); final[through] = 0
for k in range(FOLDS):
    there = through[fold[through] == k]
    final[there] = (quick[there] + ask(learn(usable[fold[usable] != k]), there)) / 2
score = 1 / (1 + np.exp(-final))
say("net done")

# --- how good is it, counted as a person would: a leak is found when something on its lines is reported ---
best = np.zeros(len(kind)); g = own >= 0; np.maximum.at(best, own[g], score[g])
def rate(t):
    f = best >= t; tp, fp = (f & (kind == 2)).sum(), (f & (kind == 0)).sum()
    return tp / (kind == 2).sum(), tp / max(tp + fp, 1), ((y == -1) & (score >= t)).sum()
grid = np.round(np.concatenate([np.arange(.01, .1, .0025), np.arange(.1, .99, .01)]), 4)
for r in (.98, .97, .96, .95, .92, .9, .85, .8, .7, .6):
    t = max((t for t in grid if rate(t)[0] >= r), default=None)
    if t: say("limit %.4f found %.3f right %.3f, unmarked shown %d" % (t, *rate(t)))
maybe = max(t for t in grid if rate(t)[0] >= .955)
note = min(t for t in grid if t >= maybe and rate(t)[1] >= .85)
fair = np.where(y == -1, 1.0, 1.0) * weight
sure = next((t for t in np.arange(note, .999, .005) if fair[(score >= t) & ~yes].sum() <= .03 * fair[score >= t].sum()), .99)
for name, t in (("possible", maybe), ("worth a look", note), ("sure", sure)): say(name, "from %.4f: found %.3f right %.3f, unmarked %d" % (t, *rate(t)))
np.save(raw + ".score.npy", score)

# --- the one that goes into the program learned from everything ---
m, net = trees(np.where(use)[0]), learn(usable)
b = struct.pack("<fffffhh", float(m._baseline_prediction[0, 0]), maybe, note, sure, limit, X.shape[1], len(m._predictors))
for (t,) in m._predictors:
    b += struct.pack("<h", len(t.nodes))
    for q in t.nodes:
        b += struct.pack("<hhhf", -1, 0, 0, q["value"]) if q["is_leaf"] else struct.pack("<hhhf", q["feature_idx"], q["left"], q["right"], q["num_threshold"])
f32 = lambda x: np.asarray(x, "<f4").tobytes()
def small(x):
    x = x.detach().numpy(); s = max(float(np.abs(x).max()), 1e-9) / 127
    return struct.pack("<f", s) + np.clip(np.round(x / s), -127, 127).astype(np.int8).tobytes()
b += struct.pack("<hhh", D, H, H2) + f32(mean) + f32(1 / spread)
for l in (net.a, net.b, net.c, net.o): b += f32(l.weight.detach().numpy()) + f32(l.bias.detach().numpy())
b += small(net.e.weight) + small(net.l.weight)
open(out, "wb").write(b); say(len(b) >> 10, "KB")
# A few places with their scores, to prove that the program counts the same.
pick = np.concatenate([through[:: max(1, len(through) // 40)], np.where(quick < limit)[0][:5]])
q = m.decision_function(X[pick]); z = q.copy(); on = q >= limit
z[on] = (q[on] + net(near(pick[on]), *bags(pick[on])).detach().numpy()) / 2
json.dump([{"f": X[r].tolist(), "w": ind[ptr[r]:ptr[r + 1]].tolist(), "z": round(float(v), 4)} for r, v in zip(pick, z)], open(raw + ".proof.json", "w"))
