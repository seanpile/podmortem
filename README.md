# Podmortem

A TUI application that queries DataDog logs, identifies "dead" containers (no recent logs), and displays their last log messages to help debug crashes and OOMs.

## Overview

When containers crash, get OOM-killed, or otherwise die unexpectedly, their last log messages often contain critical debugging information. Podmortem helps you quickly find these dead containers and examine their final logs without manually sifting through DataDog's UI.

## Installation

```bash
go install github.com/seanpile/podmortem/cmd/podmortem@latest
```

Or build from source:

```bash
git clone https://github.com/seanpile/podmortem.git
cd podmortem
go build -o podmortem ./cmd/podmortem
```

## Configuration

Podmortem requires DataDog API credentials via environment variables:

| Variable | Description |
|----------|-------------|
| `DD_API_KEY` | Your DataDog API key (identifies your organization) |
| `DD_APP_KEY` | Your DataDog Application key (grants read access to logs) |

Both keys are required to query logs. You can find or create these keys in your [DataDog API settings](https://app.datadoghq.com/organization-settings/api-keys).

```bash
export DD_API_KEY="your-api-key"
export DD_APP_KEY="your-app-key"
```

## Usage

```bash
podmortem --query "service:my-app" [flags]
```

### Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--query` | `-q` | (required) | DataDog log query |
| `--from` | `-f` | `1h` | Start of time window (e.g., `1h`, `30m`, `2d`, or `2025-01-28T12:00:00`) |
| `--to` | | `now` | End of time window (e.g., `now`, `1h`, or `2025-01-28T16:00:00`) |
| `--dead-threshold` | `-t` | `5m` | Duration without logs to consider a container dead |
| `--last-logs` | `-n` | `50` | Number of logs to display per container |
| `--site` | | `datadoghq.com` | DataDog site (use `datadoghq.eu` for EU) |
| `--container-facet` | | `@container_id` | DataDog facet for container ID |
| `--exclude-terms` | `-x` | | Comma-separated terms to exclude containers (e.g., `shutdown,SIGTERM,graceful`) |
| `--json` | | `false` | Output results as JSON instead of running TUI |

### Container Facet

The `--container-facet` flag specifies which DataDog field contains the container ID:

- `@container_id` (default) - Container ID stored as a log **attribute**
- `container_id` - Container ID stored as a **tag** (common with Kubernetes/Docker)

To find the correct value, check a log in DataDog's Log Explorer and see whether `container_id` appears in the Tags section or Attributes section.

### Examples

Find dead containers for a specific service:

```bash
podmortem -q "service:my-app"
```

Search for containers that died in a specific time window:

```bash
podmortem -q "service:my-app" --from 2025-01-28T12:00:00 --to 2025-01-28T16:00:00
```

Search for containers that died between 2 days ago and 1 hour ago:

```bash
podmortem -q "service:my-app" --from 2d --to 1h
```

Exclude gracefully shutdown containers (those with "shutdown" or "SIGTERM" in their last logs):

```bash
podmortem -q "service:my-app" --exclude-terms "shutdown,SIGTERM,graceful"
```

Use a longer dead threshold (10 minutes without logs = dead):

```bash
podmortem -q "service:my-app" --dead-threshold 10m
```

Show more logs per container:

```bash
podmortem -q "service:my-app" --last-logs 100
```

Output results as JSON (useful for scripting or piping to other tools):

```bash
podmortem -q "service:my-app" --json > dead_containers.json
```

Use EU DataDog region:

```bash
podmortem -q "service:my-app" --site datadoghq.eu
```

## Interface

### Container List View

Shows all dead containers sorted by when they were last seen (most recently dead first). Each line shows the container ID, time since last log, status, and the last log message:

```
╭─ Dead Containers (3 found) ──────────────────────────────────────────────────╮
│                                                                              │
│  ▸ abc123def456  5m ago   [error] OOM killer invoked, process terminated     │
│    789xyz012345  23m ago  [info]  Processing batch complete                  │
│    fedcba987654  45m ago  [warn]  Memory usage at 95%                        │
│                                                                              │
╰──────────────────────────────────────────────────────────────────────────────╯
```

### Log Detail View

Shows the last N logs for a selected container, with a position indicator:

```
╭─ Container: abc123def456  [1/3] ─────────────────────────────────────────────╮
│                                                                              │
│ 2024-01-15 10:23:45  [error] OOM killer invoked                              │
│ 2024-01-15 10:23:44  [warn]  Memory usage at 95%                             │
│ 2024-01-15 10:23:42  [info]  Processing batch 4523                           │
│                                                                              │
╰──────────────────────────────────────────────────────────────────────────────╯
```

### Key Bindings

#### Container List View

| Key | Action |
|-----|--------|
| `↑` / `k` | Move up |
| `↓` / `j` | Move down |
| `Enter` | Select container / view logs |
| `q` | Quit |

#### Log Detail View

| Key | Action |
|-----|--------|
| `↑` / `k` | Scroll up |
| `↓` / `j` | Scroll down |
| `Ctrl+p` | Previous container |
| `Ctrl+n` | Next container |
| `o` | Open in DataDog (browser) |
| `Esc` | Back to list |
| `q` | Quit |

## JSON Output

When using `--json`, the output format is:

```json
{
  "query": "service:my-app",
  "from": "1h",
  "to": "now",
  "dead_threshold": "5m0s",
  "containers": [
    {
      "id": "abc123def456...",
      "last_seen": "2025-01-29T10:00:00Z",
      "logs": [
        {
          "timestamp": "2025-01-29T09:59:00Z",
          "status": "error",
          "message": "OOM killed",
          "service": "my-app",
          "host": "host-1"
        }
      ]
    }
  ]
}
```

## How It Works

1. **Aggregates containers** using DataDog's Analytics API to efficiently get all unique `container_id` values
2. **Fetches timestamps in parallel** - uses a worker pool (10 concurrent requests) to quickly get last-seen times for all containers
3. **Identifies dead containers** - filters to containers with no logs in the specified threshold relative to the `--to` time
4. **Filters by exclude terms** (optional) - removes containers that have excluded terms in their last logs (useful for ignoring graceful shutdowns)
5. **Lazy-loads logs** - only fetches detailed logs when you select a specific container (TUI mode)
6. **Parallel log fetching** - in JSON mode, fetches logs for all containers concurrently

This approach is efficient even for production workloads with millions of logs, since queries use aggregation and parallelization.

## Requirements

- Go 1.21 or later
- DataDog account with API access
- Logs must have `container_id` field (standard for containerized workloads)

## License

MIT
