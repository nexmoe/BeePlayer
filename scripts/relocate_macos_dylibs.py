"""Copy a native build prefix's macOS dylibs to a standalone bundle."""
import os
from pathlib import Path
import shutil
import subprocess
import sys


def output(*args):
    return subprocess.check_output(args, text=True)


def relocate(source, destination):
    libraries = {}
    for file in sorted(source.glob("*.dylib")):
        real = file.resolve(strict=True)
        if real not in libraries:
            install_id = output("otool", "-D", str(real)).splitlines()[1].strip()
            libraries[real] = Path(install_id).name

    if not libraries or len(set(libraries.values())) != len(libraries):
        raise ValueError("missing or ambiguous dylib install IDs")

    # mpv is opened by name. Vulkan also loads a driver through an ICD
    # manifest, which build_lgpl_macos.sh rewrites after relocation.
    by_name = {name: real for real, name in libraries.items()}
    pending = ["libmpv.2.dylib"]
    if any((directory / "MoltenVK_icd.json").is_file() for directory in (
        source.parent / "etc/vulkan/icd.d", source, destination
    )):
        pending.extend(name for name in by_name if name.startswith(("libMoltenVK", "libvulkan")))

    swift_sdk = Path(os.environ["SDKROOT"]) / "usr/lib/swift"
    seen = set()
    while pending:
        name = pending.pop()
        if name in seen:
            continue
        seen.add(name)
        real = by_name[name]
        target = destination / name
        shutil.copyfile(real, target)
        changes = ["-id", f"@rpath/{name}"]
        for line in output("otool", "-l", str(real)).splitlines():
            line = line.strip()
            if line.startswith("path "):
                path = line.removeprefix("path ").rsplit(" (offset ", 1)[0]
                changes.extend(("-delete_rpath", path))

        for line in output("otool", "-L", str(real)).splitlines()[2:]:
            library = line.strip().split(" (compatibility version", 1)[0]
            if library.startswith(("/usr/lib/", "/System/Library/")):
                continue
            filename = Path(library).name
            if library == f"@rpath/{filename}" and filename.startswith("libswift"):
                if (swift_sdk / Path(filename).with_suffix(".tbd")).is_file():
                    changes.extend(("-change", library, f"/usr/lib/swift/{filename}"))
                    continue
            if library.startswith(("@rpath/", "@loader_path/")):
                path = source / filename
            else:
                path = Path(library)
            sibling = libraries.get(path.resolve()) if path.is_absolute() else None
            if sibling is None:
                raise ValueError(f"{name} imports a library outside the pinned build: {library}")
            pending.append(sibling)
            changes.extend(("-change", library, f"@loader_path/{sibling}"))

        subprocess.run(["install_name_tool", *changes, str(target)], check=True)
        subprocess.run(["strip", "-x", str(target)], check=True)
        subprocess.run(["codesign", "--force", "--sign", "-", str(target)], check=True)


if __name__ == "__main__":
    relocate(*(Path(arg).resolve(strict=True) for arg in sys.argv[1:]))
