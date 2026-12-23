# Terrat 3.2.0 process measurements

One window and one pane on Linux x86-64, Intel Core i5-8500, Ubuntu 26.04, Go 1.23.0, Xvfb 1280×800 at 24-bit depth. The comparison uses local builds of v3.1.2 and v3.2.0 with identical compiler flags. [Raw data](results.csv) contains all nine launches in rotated order.

| Build | Idle CPU | Idle RSS | Redraw CPU | Redraw RSS | Highest sampled RSS |
|---|---:|---:|---:|---:|---:|
| 3.1.2 | 0.50% | 15.84 MiB | 11.20% | 15.91 MiB | 17.28 MiB |
| 3.2.0, Rewind off | 0.50% | 15.88 MiB | 11.82% | 16.14 MiB | 18.70 MiB |
| 3.2.0, Rewind on | 0.75% | 15.81 MiB | 11.57% | 16.42 MiB | 19.45 MiB |

CPU is process user plus system time divided by wall time, where 100% is one logical core. RSS is resident memory from Linux procfs sampled every 50 ms. The first four columns show the median of three per-run averages. The last column is the highest sample across both phases and all trials. Neither the child nor Xvfb is included.

After a 600 ms warmup, each run waits four seconds, then sends 240 frames of 20 changing 71-character lines over a real PTY at 30 Hz for eight seconds using the alternate screen. The X server ran without hardware acceleration. Background activity was uncontrolled. The CPU ranges overlap, so the small difference between on and off does not establish a speed advantage. This short workload does not fill the history buffer or measure multiple panes, latency, or GPU use.

## Reproduce

Build the two Git tags in separate directories using Go and Make. Use Python 3, Xvfb and xauth on Linux. Keep both binaries away from portable config.json files. From the 3.2.0 tree, run the following with the 3.1.2 checkout in ../baseline312.

```sh
(cd ../baseline312 && GOFLAGS=-buildvcs=false make build)
GOFLAGS=-buildvcs=false make build
xvfb-run -a -s '-screen 0 1280x800x24' python3 benchmarks/rewind.py ../baseline312/terrat ./terrat
```
