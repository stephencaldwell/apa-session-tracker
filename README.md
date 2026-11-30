# APA Session Tracker

Go server + SQLite for the team dues/attendance tracker. The page in `web/` is embedded in the binary.

```
go build -o apa . && ./apa            # http://localhost:8080, data in ./apa.db
```

Flags / env: `-addr` (`APA_ADDR`, default `:8080`), `-db` (`APA_DB`, default `apa.db`).
Set `APA_PASSWORD` (and optionally `APA_USER`, default `captain`) to require HTTP basic auth for the whole site.

A new database is seeded with the sample "Rack Attack" roster; any edit clears the sample banner.

## API (every call returns the full state JSON)

| Method | Path | Body |
|---|---|---|
| GET | `/api/state` | |
| PUT | `/api/settings` | any of `team, session, start, weeks, dues, rule` |
| POST | `/api/players` | `{name}` |
| PATCH / DELETE | `/api/players/{id}` | `{name}` |
| PUT | `/api/marks/{playerId}/{week}` | `{played, paid}` |
| DELETE | `/api/marks` | clears every mark |
| POST | `/api/weeks/{week}/pay-all` | |
| PUT | `/api/weeks/{week}/extra` | `{amount, note}`: extra owed by each player who played that week (forfeit/ghost fee); `0` and `""` removes it |
| DELETE | `/api/weeks/{week}` | clears that week |

## Docker

```
docker build -t apa . && docker run -d --name apa -v apa-data:/data -p 8080:8080 apa
```

nginx: replace the `root /var/www/apa` block with `proxy_pass http://apa:8080;` (as in the mango config).
