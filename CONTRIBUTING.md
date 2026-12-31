# Changes

1. For anything bigger than a small fix, open an issue first.
2. Make a branch, add a test for what you change, and run:

```sh
go vet ./... && go test ./...
cd cloud && npm install --no-save --package-lock=false typescript@5 wrangler@4 && npm run check && npm test
```

On Linux the sandbox tests need `bubblewrap` and `netcat-openbsd`, and a normal user, not root.

3. Sign off each commit with `git commit -s`. With it you say that the work is yours to give, as in the [Developer Certificate of Origin](https://developercertificate.org/), and that it comes under the license of this repository.

Never put real keys, tokens or data of other people in code, tests or issues.
