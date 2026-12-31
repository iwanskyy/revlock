import { readFile } from "node:fs/promises";
import { createServer } from "node:http";
import { fileURLToPath } from "node:url";

const pages = { "/": ["index.html", "text/html; charset=utf-8"], "/app.js": ["app.js", "text/javascript"], "/style.css": ["style.css", "text/css"] };

/** The whole app. Notes live in memory, so they are gone after a restart. A database is a good next step. */
export function app() {
  const notes = [];
  const json = (res, code, data) => res.writeHead(code, { "content-type": "application/json" }).end(JSON.stringify(data));
  return createServer(async (req, res) => {
    const { pathname } = new URL(req.url, "http://localhost");
    if (pathname === "/api/notes" && req.method === "GET") return json(res, 200, notes);
    if (pathname === "/api/notes" && req.method === "POST") {
      let body = "";
      for await (const part of req) if ((body += part).length > 10_000) return json(res, 413, { error: "This note is too long" });
      let text;
      try { text = JSON.parse(body).text; } catch {}
      if (typeof text !== "string" || !text.trim()) return json(res, 400, { error: "Write something first" });
      const note = { id: notes.length + 1, text: text.trim() };
      notes.push(note);
      return json(res, 201, note);
    }
    const page = req.method === "GET" && Object.hasOwn(pages, pathname) && pages[pathname];
    if (!page) return json(res, 404, { error: "There is nothing here" });
    res.writeHead(200, { "content-type": page[1] }).end(await readFile(new URL("public/" + page[0], import.meta.url)));
  });
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const port = Number(process.env.PORT ?? 3000);
  app().listen(port, () => console.log(`Open http://localhost:${port}`));
}
