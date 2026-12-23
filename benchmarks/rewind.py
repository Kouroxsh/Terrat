"""Run under xvfb-run -a -s '-screen 0 1280x800x24'. Arguments: old and new binaries."""
import csv
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

def draw():
    Path("ready").touch()
    while not Path("start").exists():
        time.sleep(.02)
    os.write(1, b"\033[?1049h")
    start = time.monotonic()
    for i in range(240):
        line = f"frame {i:04d} " + "x" * 60
        os.write(1, ("\033[H" + "\r\n".join([line] * 20)).encode())
        time.sleep(max(0, start + (i + 1) / 30 - time.monotonic()))
    Path("done").touch()
    time.sleep(.6)
    os.write(1, b"\033[?1049l")

def measure(p, duration):
    def cpu():
        return sum(map(int, Path(f"/proc/{p.pid}/stat").read_text().rsplit(")",1)[1].split()[11:13]))
    begin = time.monotonic()
    base = cpu()
    rss = []
    while time.monotonic() - begin < duration:
        if p.poll() is not None:
            raise RuntimeError("terminal exited early")
        rss.append(int(Path(f"/proc/{p.pid}/statm").read_text().split()[1]) * os.sysconf("SC_PAGE_SIZE") / 2**20)
        time.sleep(.05)
    pct = (cpu()-base)*100/os.sysconf("SC_CLK_TCK")/(time.monotonic()-begin)
    return round(pct,2), round(sum(rss)/len(rss),2), round(max(rss),2)

def run(binary, enabled):
    with tempfile.TemporaryDirectory() as d:
        path = Path(d)
        cfg = path / "terrat/config.json"
        cfg.parent.mkdir()
        cfg.write_text(json.dumps(dict(welcomed=True, theme="terrat", rewind=enabled)))
        env = dict(os.environ, HOME=d, XDG_CONFIG_HOME=d)
        with subprocess.Popen([binary, "-e", sys.executable, str(Path(__file__).resolve()), "draw"], cwd=d, env=env) as p:
            try:
                for _ in range(200):
                    if (path/"ready").exists():
                        break
                    time.sleep(.025)
                else:
                    raise RuntimeError("PTY not ready")
                time.sleep(.6)
                idle = measure(p, 4)
                (path/"start").touch()
                active = measure(p, 8)
                if p.wait(timeout=4) or not (path/"done").exists():
                    raise RuntimeError("workload incomplete")
                return idle, active
            finally:
                if p.poll() is None:
                    p.terminate()

if __name__ == "__main__":
    if sys.argv[1:] == ["draw"]:
        draw()
    else:
        old, new = [str(Path(x).resolve()) for x in sys.argv[1:]]
        cases = [("3.1.2", old, False), ("3.2.0-off",new,False), ("3.2.0-on",new,True)]
        out = csv.writer(sys.stdout,lineterminator="\n")
        out.writerow(["trial","mode","phase","cpu_pct_one_core","mean_rss_mib","peak_sample_rss_mib"])
        for n in range(3):
            for name,binary,enabled in cases[n:]+cases[:n]:
                for phase,row in zip(["idle","redraw"],run(binary,enabled)):
                    out.writerow([n+1,name,phase,*row])
                sys.stdout.flush()
