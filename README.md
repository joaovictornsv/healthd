# healthd

A small health monitor for Linux machines. A background service watches a few key indicators (battery, temperatures, CPU load, memory, swap, disk usage, kernel errors) and sends a desktop notification when something goes wrong. A panel icon shows whether anything is wrong right now, and a terminal dashboard shows the current state and recent history.

## Parts

- `healthd`: the background service. Detects hardware, samples indicators every 10s, runs alerts, sends notifications, keeps history, serves an API on a unix socket.
- `health`: the client. An interactive dashboard, plus one-shot commands for status, alert history, snoozes, and checking what is using the machine.

## Install

```sh
go install ./cmd/...           # installs health and healthd into ~/go/bin
healthd install-service        # run healthd in the background on login
```

For development, `go build -o bin/ ./cmd/...` builds into `./bin`.

## Run

```sh
healthd detect                  # what was detected and which thresholds apply
healthd                         # run in the foreground instead of as a service
```

On first run `healthd` writes a starter config to `~/.config/healthd/config.toml` with the detected hardware and every default as a comment. History goes to `~/.local/state/healthd/history.db`.

```sh
health                          # dashboard (q quits, ? shows keys)
health status                   # one-shot status table
health check                    # is there room for heavy work? (exit 0 yes, 3 busy)
health top                      # what is using the machine, by project and session
health events                   # past alerts
health snooze cpu_load 1h       # or 30m, until-resolved
health unsnooze cpu_load
health reload                   # re-read config and re-detect hardware
```

## Checking before heavy work

`health check` is made for scripts and coding agents that share a machine. It measures for 2 seconds and prints `OK`, or `BUSY` with the reasons and the biggest users. It exits 0 when there is room, 3 when busy, and 1 or 2 when something is wrong.

```sh
health check --wait 10m && npm test    # wait for room, then run
health check --json                    # same, for programs
```

The limits are lower than the alert thresholds, and can be changed:

```toml
[check]
memory = 65    # % used
cpu = 80       # % of all CPUs, right now
cpu_temp = 90  # °C
```

It is a check, not a lock: two sessions that check at the same moment can both get `OK`.

`health top` groups processes by git checkout, and by agent session or container when there is one. Only agent sessions started by T3 Code are recognised; others are grouped by checkout alone. It only shows program names, never arguments, since those can hold passwords and keys.

Both read `/proc` directly and don't need `healthd` to be running.

## Panel icon

The icon shows whether something is wrong right now: a heart when all is good, an amber triangle for a warning, a red octagon for a critical alert, and a dimmed heart with a "z" when every active alert is snoozed. Click it to see and snooze active alerts, see what was resolved in the last day, or open the dashboard.

It needs a panel that supports StatusNotifierItem: Cinnamon, KDE and most others do; GNOME needs the AppIndicator extension. Without one, `healthd` only sends notifications.

```toml
[tray]
show = "alerts"            # only while an alert is active (not the unplug reminder); default "always"
terminal = ["kitty", "-e"] # for "Open dashboard"; default: the desktop's terminal
# enabled = false          # no icon
```

## Unplug reminder

Keeping a laptop battery at 100% all the time wears it out faster. Set `unplug_at` under `[battery]` to get one notification per charge when the battery reaches that level while plugged in. It is off by default, and can be snoozed on its own with `health snooze battery_charge 4h`. Setting `enabled = false` under `[battery]` turns it off too.

```toml
[battery]
unplug_at = 80
```

## Kernel errors and the boot check

The kernel indicator watches the kernel log for errors: out of memory, I/O and filesystem errors, thermal problems, and PCIe link errors (e.g. a failing NVMe link logging `RxErr`). These are critical; a process killed because its container or service hit its own memory limit is only a warning. Since `healthd` starts at login, it also scans what was logged before: this boot so far and the previous boot, which catches a boot that froze. About 3 minutes after it starts it sends one summary notification per boot: what it found, or "all good".

Options live in `[kernel]` and `[kernel.boot_summary]` in the config; the starter config lists them with their defaults. See [Kernel errors](docs/design.md#kernel-errors) and [Boot check](docs/design.md#boot-check).

## Docs

- [Design](docs/design.md)
- [Portability: assumptions to remove](docs/portability.md)

## License

[MIT](LICENSE). The built-in alert sounds in `internal/notify/sounds/` are by Universfield on Pixabay and are under the Pixabay Content License instead; see [their README](internal/notify/sounds/README.md).
