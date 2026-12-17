# mergetop

mergetop shows GitHub pull request throughput for groups of repositories in
your terminal. It counts PRs opened today by their current outcome and all
PRs merged today, including PRs opened on earlier dates. It also shows open
PRs, recent merges, and the GitHub API quota when available.

## Quick start

1. [Install mergetop](#install) with Homebrew or Go.
2. Run `mergetop --demo` to try the dashboard with offline sample data. Press
   `?` for keys and Ctrl+C to quit.
3. Save a copy of [config.example.yaml](config.example.yaml) at the default
   config path shown by `mergetop --help`. Create the parent directory if
   needed and replace the example repositories with your own `owner/repo`
   names. Run `mergetop --check-config` to validate the file.
4. Install the [GitHub CLI](https://cli.github.com/), sign in to an account
   with access to your repositories, and start mergetop.

   ```sh
   gh auth login --hostname github.com
   mergetop
   ```

### Install

With Homebrew:

```sh
brew install gregmushen/tap/mergetop
```

With Go 1.26 or later:

```sh
go install github.com/gregmushen/mergetop/cmd/mergetop@latest
```

Add your Go binary directory to `PATH`. Go installs into `GOBIN` when set,
or the `bin` directory of your Go workspace (`$HOME/go/bin` by default).

## Config reference

The default file is `$XDG_CONFIG_HOME/mergetop/config.yaml` when
`XDG_CONFIG_HOME` is an absolute path. Otherwise it is
`~/.config/mergetop/config.yaml`. Use `--config PATH` to load a different file.

| Key | Default | Accepted values and behavior |
| --- | --- | --- |
| `projects` | Required | YAML mapping of one or more named project groups. The dashboard follows their file order. |
| `projects.<name>` | Required per group | Any nonblank project name with a `repositories` list. |
| `projects.<name>.repositories` | Required per group | One or more GitHub `owner/repo` names. A repository can appear in several projects and is fetched and counted in All once. Duplicates within a project are rejected, regardless of case. |
| `timezone` | System timezone | An IANA timezone such as `America/Los_Angeles` or `UTC`. This sets the day boundaries and displayed times. |
| `refresh_interval` | `5m` | A Go duration of at least `30s` between automatic refreshes, such as `10m`. |
| `stale_after` | Three refresh intervals | A positive Go duration, such as `15m`. The dashboard keeps the last successful PR data through failed refreshes and flags it as stale when it passes this age. |
| `queue` | Disabled | Optional mapping with exactly one of `file`, `gist`, or `url`. See [Optional queue](#optional-queue). |

## Flags

| Flag | Action |
| --- | --- |
| `-h`, `--help` | Show usage, keys, and the resolved config path. |
| `--config PATH` | Read the specified config file. |
| `--demo` | Run the dashboard or `--once` offline with sample data and no config or GitHub login. |
| `--once` | Print one report and exit. |
| `-v` | With `--once`, list the individual PRs opened or merged today. |
| `--repos` | List the unique configured repositories offline. |
| `--check-config` | Validate the config offline. |
| `--version` | Print the build version. |

## Keys

| Key | Action |
| --- | --- |
| `?` | Open or close keyboard help. |
| `0` or `a` | Show all projects. |
| `1`–`9` | Select one of the first nine projects in config order. |
| Tab | Cycle through all projects. |
| `r` | Refresh. |
| `q` | Toggle the full queue when configured. |
| Up / Down or `k` / `j` | Scroll the full queue. |
| Ctrl+C | Quit. |

## Optional queue

The queue shows a publisher's snapshot of work alongside PR throughput in the
dashboard and in `--once`. Choose one source under `queue`.

**Local file**. Use an absolute path or a path relative to the config file's
directory.

```yaml
queue:
  file: queue.json
```

**GitHub Gist**. Use the ID of a Gist that your GitHub CLI login can read.
The Gist must contain a file named `queue.json`.

```yaml
queue:
  gist: "YOUR_GIST_ID"
```

**HTTPS endpoint**. Serve the snapshot directly at the URL. The URL and any
redirect targets must use HTTPS without username or password.

```yaml
queue:
  url: https://example.org/queue.json
```

### queue.json v1

This complete snapshot contains one item in each of two stages. See the
[queue.json v1 contract](docs/queue-format.md) for all fields, validation
rules, and limits, or copy [the example file](examples/queue.example.json).

```json
{
  "version": 1,
  "updated_at": "2026-01-15T18:30:00Z",
  "total": 2,
  "stages": [
    {
      "name": "Review PR",
      "count": 1,
      "items": [
        {"id": "Q-42", "repo": "example-org/widgets", "title": "Add keyboard help"}
      ]
    },
    {
      "name": "Queued",
      "count": 1,
      "items": [
        {"id": "Q-43", "repo": "example-org/gateway", "title": "Improve error messages"}
      ]
    }
  ]
}
```

The [reference publisher](examples/queue-from-tsv) uses Python 3.7 or later.
From a copy of this repository, pipe headerless TSV with stage, ID, repo, and
title columns into the script to write a snapshot to stdout.

```sh
printf 'Review PR\tQ-42\texample-org/widgets\tAdd keyboard help\n' |
  examples/queue-from-tsv > queue.json
```

Save the output next to your config for `queue.file`, put it in a Gist for
`queue.gist`, or serve it over HTTPS for `queue.url`. The displayed age comes
from the publisher's `updated_at`, including when GitHub returns a cached
snapshot.

**Queue unavailable** means mergetop has no snapshot to display for that
refresh. The message gives the reason, such as a missing file, failed
request, or invalid snapshot. PR totals continue to refresh independently.
A valid empty snapshot displays `Queue 0`.

## Troubleshooting

- **GitHub CLI login**. Make sure `gh` is on your `PATH`, then run
  `gh auth status --hostname github.com`. If needed, sign in with
  `gh auth login --hostname github.com`. Check that the account can read the
  configured repos, then press `r` or rerun `mergetop --once`.
- **Rate limits**. A successful refresh needs at least three GitHub REST
  requests per unique repository, with extra requests for pagination and a
  configured Gist. The dashboard shows quota when available and pauses
  refreshes until the reported reset time when GitHub supplies one. Increase
  `refresh_interval` if you regularly hit the limit.
- **Unexpected day totals**. “Today” runs from midnight in the configured
  `timezone` or the system timezone. Set an explicit IANA name such as
  `America/Los_Angeles` for shared day boundaries. `mergetop --once` prints the
  exact start and end of the current window.

## Privacy

Live mode uses your `gh` login to make read-only GitHub API requests over
HTTPS. GitHub receives the configured repository names and the ID of any
configured Gist. A local queue adds no network requests of its own. An HTTPS
queue sends a GET to the configured server without GitHub credentials, PR
data, or local files. mergetop has no telemetry, uploads, or update checks.
The demo is offline.
