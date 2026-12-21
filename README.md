# Foundation

Minimalist, self-hosted deployment CLI for Linux VPS servers. One Go binary runs on both your laptop (client) and your server (`/usr/local/bin/foundation`), with zero client config files and human-readable server state under `/srv/foundation/`.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/elliottstorey/foundation/main/install.sh | sh
```

Or build from source:

```bash
go build -o foundation .
```

## Quick Start

```bash
# 1. Bootstrap a fresh Linux VPS
foundation init -s root@203.0.113.10
export FOUNDATION_SERVER=root@203.0.113.10

# 2. Explicitly create a project
foundation project create myapp
cd ~/code/myapp   # directory name matches "myapp", so -p is inferred

# 3. Add a database (auto-mounts /var/lib/postgresql/data)
foundation service add postgres:16-alpine -e POSTGRES_PASSWORD=secret

# 4. Add a Git-backed app (builds with Dockerfile or Railpack)
foundation service add https://github.com/you/api.git --branch main --port 8080

# 5. Set env (rolls out immediately; PORT also updates Caddy) & attach a domain
foundation env set api DATABASE_URL=postgres://postgres:secret@postgres:5432/postgres
foundation domain add api api.example.com

# 6. Operate
foundation status
foundation service ls
foundation service logs api
foundation service exec api
foundation service deploy -p otherapp api
```

## Commands

Global flags: `-s, --server <host>` (or `FOUNDATION_SERVER`), `-p, --project <project>` (inferred from current directory if it exists on the server).

- `foundation init [-s <host>] [--local] [-y]`
- `foundation status`
- `foundation project ls | create [project] | rm [project] [-y]`
- `foundation service ls | add [name] [source] [--branch <ref>] [--port <n>] [-e K=V] [-v <path>] | deploy [service] | restart [service] | logs [service] | exec [service] [cmd...] | rm [service] [-y]`
- `foundation env ls [service] | set [service] [K=V ...] | rm [service] [K ...]`
- `foundation domain ls [service] | add [service] [host] | rm [service] [host]`
- `foundation volume ls [service] | add [service] [path] | rm [service] [path] [-y]`

Missing arguments prompt interactively when running in a terminal.
