set positional-arguments
set shell := ["bash", "-cue"]

root_dir := `git rev-parse --show-toplevel`
dev_dir := root_dir / ".output" / "dev"
pg_data := dev_dir / "pgdata"
pg_port := env("DEV_PG_PORT", "5433")
pg_log := dev_dir / "postgres.log"
dashboard_dir := root_dir / "src/management-dashboard"

[private]
default:
    just --list dev

# Start a local postgres (initdb on first run) and apply the extension-service schema.
[group('dev')]
db-up:
    #!/usr/bin/env bash
    set -eu
    mkdir -p "{{dev_dir}}"
    if [ ! -f "{{pg_data}}/PG_VERSION" ]; then
        initdb -D "{{pg_data}}" -U postgres --auth=trust
    fi
    if ! pg_ctl -D "{{pg_data}}" status >/dev/null 2>&1; then
        pg_ctl -D "{{pg_data}}" -o "-p {{pg_port}} -k {{dev_dir}}" -l "{{pg_log}}" start
        until pg_isready -h 127.0.0.1 -p {{pg_port}} -U postgres >/dev/null 2>&1; do
            sleep 0.2
        done
    fi
    createdb -h 127.0.0.1 -p {{pg_port}} -U postgres extension 2>/dev/null || true

# Stop the local postgres.
[group('dev')]
db-down:
    #!/usr/bin/env bash
    set -eu
    pg_ctl -D "{{pg_data}}" stop -m fast 2>/dev/null || true

# Run the gRPC extension service in the foreground (config read from `.env`).
[group('dev')]
grpc:
    #!/usr/bin/env bash
    set -eu
    cd "{{root_dir}}/src/envoy-extension-service"
    go run .

# Run the management dashboard in the foreground (config read from `.env`).
[group('dev')]
dashboard:
    #!/usr/bin/env bash
    set -eu
    cd "{{dashboard_dir}}"
    pnpm install --frozen-lockfile
    exec pnpm dev

# Start postgres + the gRPC service + the dashboard, in the background.
[group('dev')]
up: db-up
    #!/usr/bin/env bash
    set -eu
    mkdir -p "{{dev_dir}}"
    (cd "{{root_dir}}/src/envoy-extension-service" && go build -o "{{dev_dir}}/extension-service" .)
    (cd "{{dashboard_dir}}" && pnpm install --frozen-lockfile)
    setsid nohup "{{dev_dir}}/extension-service" >"{{dev_dir}}/grpc.log" 2>&1 &
    echo $! > "{{dev_dir}}/grpc.pid"
    cd "{{dashboard_dir}}"
    setsid nohup pnpm dev >"{{dev_dir}}/dashboard.log" 2>&1 &
    echo $! > "{{dev_dir}}/dashboard.pid"
    echo "started. Logs: {{dev_dir}}/{grpc,dashboard}.log — stop with: just dev::down"

# Stop the gRPC service, the dashboard and postgres.
[group('dev')]
down:
    #!/usr/bin/env bash
    set -eu
    for name in grpc dashboard; do
        pid_file="{{dev_dir}}/$name.pid"
        if [ -f "$pid_file" ]; then
            kill -TERM -- "-$(cat "$pid_file")" 2>/dev/null || true
            rm -f "$pid_file"
        fi
    done
    pg_ctl -D "{{pg_data}}" stop -m fast 2>/dev/null || true
