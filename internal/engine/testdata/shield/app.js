// A program with holes on purpose, for the test of the shield. It listens on this computer only.
const http=require("http"),cp=require("child_process"),fs=require("fs"),path=require("path"),{DatabaseSync}=require("node:sqlite");
const db=new DatabaseSync(":memory:");db.exec("create table u(n text)");db.exec("insert into u values('ana')");
http.createServer((q,s)=>{let b="";q.on("data",c=>b+=c);q.on("end",()=>{const u=new URL(q.url,"http://x"),p=u.searchParams;
 try{let o;switch(u.pathname){case"/sql":o=JSON.stringify(db.prepare(`select n from u where n='${p.get("n")}'`).all());break;case"/order":o=JSON.stringify(db.prepare(`select n from u order by ${p.get("n")}`).all());break;case"/safe":o=JSON.stringify(db.prepare("select n from u where n=?").all(p.get("n")));break;
 case"/cmd":o=""+cp.execSync("echo "+p.get("n"));break;case"/file":o=fs.readFileSync(path.join(__dirname,"pub",p.get("n")),"utf8");break;case"/body":o=JSON.stringify(db.prepare(`select n from u where n='${JSON.parse(b).n}'`).all());break;
 case"/quiet":o="ok";break;case"/url":fetch(p.get("n")).then(()=>s.end("went"),e=>{s.statusCode=e.statusCode||500;s.end(e.message)});return}s.end(o)}catch(e){s.statusCode=e.statusCode||500;s.end(e.message)}})}).listen(0,"127.0.0.1",function(){console.log("up "+this.address().port)});
