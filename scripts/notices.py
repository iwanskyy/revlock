# Collects the licences of everything the program contains. Run it when a library changes.
import pathlib,re,subprocess
run=lambda c: subprocess.run(c,shell=True,capture_output=True,text=True,check=True).stdout.strip()
o=["Revlock contains work of other people. Their licences:\n"]
def add(n,t): o.append("="*78+"\n"+n+"\n"+"="*78+"\n\n"+t.strip()+"\n")
root=pathlib.Path(run("go env GOROOT"))
add("Go standard library",next(p for p in (root/"LICENSE",root.parent/"LICENSE") if p.exists()).read_text())
for m in run("go list -deps ./cmd/revlock | xargs -n50 go list -f '{{if .Module}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}' | sort -u").split("\n"):
    p=m.split(" ")
    if len(p)<3 or p[0]=="revlock": continue
    l=[x for x in sorted(pathlib.Path(p[2]).iterdir()) if re.match(r"(?i)(licen[cs]e|copying|notice)",x.name) and x.is_file()]
    assert l,p
    add(p[0]+" "+p[1],"\n\n".join(x.read_text(errors="replace") for x in l))
for n,g in (("Secret rules from Betterleaks and Gitleaks, and what the judge learned from","internal/scan/rules/LICENSE*"),("Token table of tiktoken","internal/tokens/LICENSE*"),("Sandbox profile based on Anthropic sandbox-runtime, changed","internal/box/LICENSE*"),("Sealing of push messages after webpush-go, changed","internal/push/LICENSE*"),("Manrope","internal/daemon/ui/f/Manrope-LICENSE.txt"),("DM Mono","internal/daemon/ui/f/DMMono-LICENSE.txt")):
    l=list(pathlib.Path(".").glob(g)); assert l,g
    add(n,l[0].read_text())
pathlib.Path("internal/notices/notices.txt").write_text("\n".join(o))
