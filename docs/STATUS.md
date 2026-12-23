# Status for scripts

`anti-freeze status` tells other programs, such as a build script or an AI coding agent, whether the Mac has room for more work right now. It prints JSON and exits. Nothing is sent anywhere. The program that runs it is the only one that sees the answer.

```bash
/Applications/Anti-Freeze.app/Contents/MacOS/Anti-Freeze status
```

To find out how many jobs of a given size to run at once, add `--job-gb` with the memory one job needs, in GB:

```bash
/Applications/Anti-Freeze.app/Contents/MacOS/Anti-Freeze status --job-gb 4
```

## What it prints

The numbers below are made up:

```json
{
  "schema": 1,
  "source": "app",
  "time": "2026-12-23T10:15:05Z",
  "ageSeconds": 2.1,
  "state": "ok",
  "label": "Plenty of room",
  "spareRoomBytes": 10737418240,
  "spareMemoryBytes": 6442450944,
  "swapUsedBytes": 1073741824,
  "diskFreeBytes": 85899345920,
  "pressure": "normal",
  "jobsThatFit": 1,
  "jobSizeBytes": 4294967296
}
```

| Field | Meaning |
|---|---|
| `schema` | Version of this format. It goes up only if a field changes meaning or is removed. New fields can appear at any time. |
| `source` | `app` is the running menu bar app's own verdict, the same one the icon shows, including its trend checks and its 60-second hold before showing a better state. `live` means the app isn't running (or its last sample is over 15 seconds old), so this is a one-off reading. See below. |
| `time`, `ageSeconds` | When the reading was taken, and how long ago. |
| `state` | `ok`, `tight` or `critical`. These are "Plenty of room", "Getting tight" and "Slowdown likely" in the menu bar. |
| `label` | The menu bar's words for the state. |
| `spareRoomBytes` | The menu bar's "to spare" number: memory not in use plus the swap the Mac can still take comfortably. |
| `spareMemoryBytes` | Memory not in use, leaving swap out. |
| `swapUsedBytes`, `diskFreeBytes` | Swap in use, and free disk (counting space macOS can purge). |
| `pressure` | macOS memory pressure: `normal`, `warn`, `critical` or `unknown`. |
| `causes` | `live` only: which rules made the state worse, e.g. `pressure-warn`, `disk-reserve`. |
| `unavailable` | `live` only: readings macOS refused. A missing reading counts as no room, and if memory or pressure is missing the state is at least `tight` (cause `readings-unavailable`). |
| `jobsThatFit` | Only with `--job-gb` (0.25 to 1024). When the state is `ok`, how many jobs of that size fit in spare memory: never less than 1, and never more than the Mac's processor count. When it is `tight` or `critical`, always 1. Swap is never counted, because work spilling into swap is what slows a Mac down. |

### `app` and `live`

When Anti-Freeze is running, `status` reads the app's latest sample from its history file. It opens that file read-only. It never creates, changes or upgrades it, so it is safe to run while the app is open, even if the two are different versions.

When the app isn't running, `status` reads memory, swap, pressure and disk once and applies the rules that need no history: memory pressure and the disk reserve and floor. The swap-growth warning and the "slowdown in N minutes" forecast need several minutes of samples, so only the running app can raise those. A `live` reading can therefore say `ok` a little longer than the menu bar would. Keep Anti-Freeze running if your script depends on it.

## Exit status

* `0`: success, with the JSON on standard output.
* `1`: something went wrong, with a message on standard error. A bad argument also exits 1.

A script should treat any failure, or output it can't parse, as "run one job at a time".

## Example: parallel or one at a time

```bash
#!/bin/bash
# Run up to N builds at once when there is room, one at a time when there isn't.
AF=/Applications/Anti-Freeze.app/Contents/MacOS/Anti-Freeze
jobs=1
cpus=$(/usr/sbin/sysctl -n hw.ncpu 2>/dev/null || echo 1)
if out=$("$AF" status --job-gb 4 2>/dev/null); then
  n=$(printf '%s' "$out" | /usr/bin/plutil -extract jobsThatFit raw -o - - 2>/dev/null)
  # Only accept a whole number from 1 to the processor count. (0 or a huge
  # number would mean "unlimited" to make -j or xargs -P.)
  if [[ "$n" =~ ^[0-9]+$ ]] && (( n >= 1 && n <= cpus )); then
    jobs=$n
  fi
fi
echo "Running $jobs build(s) at once"
```

`plutil` comes with macOS and reads JSON, so the script needs nothing else installed. Check again before each new batch of builds, because a build that is already running uses up the room it was given.

Pick `--job-gb` from what one of your builds actually uses at its peak. One way to find it: watch the build in Activity Monitor once.
