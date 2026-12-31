# Your own server

Revlock runs on one computer and needs no server. One of your own adds crash reports, the app on a phone and chats in the browser. It runs in your account at Cloudflare:

```sh
python3 cloud/site/build.py YOUR_HOST
cd cloud
wrangler d1 create revlock          # put the database_id it prints into wrangler.jsonc
wrangler r2 bucket create revlock
wrangler d1 execute revlock --remote --file schema.sql
wrangler deploy
REVLOCK_CLOUD=YOUR_HOST revlock ui
```

`REVLOCK_CLOUD` has to be set whenever Revlock starts. To build it in, add `-X main.cloudHost=YOUR_HOST` to the `-ldflags` of `go build`. Limits are in `cloud/src/index.ts`: 250 MB per project, 9 GB in total, 5,000 projects.
