# Foundation

Deploy apps to your own server from one simple CLI.

Point it at your Linux server once, then deploy Git repos and containers, manage domains and environment variables, and check logs from anywhere. With automatic HTTPS, zero-downtime updates, and no config files in your projects.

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
# 1. Add your server to ~/.ssh/config (e.g. "Host prod"), then set it up
foundation init -s prod
export FOUNDATION_SERVER=prod

# 2. Create a project
foundation project create myapp
cd ~/code/myapp   # directory name matches "myapp", so -p is inferred

# 3. Add a database
foundation service add postgres:16-alpine -e POSTGRES_PASSWORD=secret

# 4. Add a Git-backed app
foundation service add https://github.com/you/api.git --branch main --port 8080

# 5. Set env vars and attach a domain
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
- `foundation domain ls [service] | add [service] [host] | redirect [service] [from] [to] | rm [service] [host]`
- `foundation volume ls [service] | add [service] [path] | rm [service] [path] [-y]`

Missing arguments prompt interactively when running in a terminal.
