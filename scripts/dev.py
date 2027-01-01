"""Run the pinned MyGo desktop watcher after four quiet seconds per edit burst."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

os.chdir(Path(__file__).resolve().parents[1])
os.environ["CGO_ENABLED"] = "0"
os.environ.setdefault("GOPROXY", "https://goproxy.cn,direct")
module = "github.com/egoist/mygo"
version = subprocess.check_output(["go", "list", "-m", "-f", "{{.Version}}", module], text=True).strip()
pin = f"{module}@{version}"
root = json.loads(subprocess.check_output(["go", "mod", "download", "-json", pin]))["Dir"]
watch = Path(root) / "cmd/mygo/watch.go"
source = watch.read_text()
# Keep polling every 250 ms. Each new snapshot change pushes the deadline out.
for old, new in [
    ("settling := false", "var deadline time.Time"),
    ("last, settling = cur, false", "last, deadline = cur, time.Time{}"),
    ("last, settling = cur, true", "last, deadline = cur, time.Now().Add(4*time.Second)"),
    ("case settling:", "case !deadline.IsZero() && !time.Now().Before(deadline):"),
    ("settling = false", "deadline = time.Time{}"),
]:
    if source.count(old) != 1:
        sys.exit(f"Review the watcher patch for {pin}: expected {old!r} once")
    source = source.replace(old, new)

with tempfile.TemporaryDirectory(prefix="beeplayer-mygo-") as tmp:
    checkout = Path(tmp) / "src"
    shutil.copytree(root, checkout)
    (checkout / "cmd/mygo/watch.go").chmod(0o600)
    (checkout / "cmd/mygo/watch.go").write_text(source)
    cli = Path(tmp) / "mygo"
    subprocess.run(["go", "build", "-trimpath", "-o", cli, "./cmd/mygo"], cwd=checkout, check=True)
    try:
        sys.exit(subprocess.call([cli, "dev", *sys.argv[1:]]))
    except KeyboardInterrupt:
        sys.exit(130)
