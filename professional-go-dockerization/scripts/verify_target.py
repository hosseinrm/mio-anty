#!/usr/bin/env python3
"""Check local ELF and optionally exact Docker-image platform without executing it.

Exit 0: requested structural checks passed; not proof of ABI, ISA, Go build
metadata, functionality or production compatibility. Exit 1: observed mismatch.
Exit 2: check could not be completed (including inability to clean the probe).
Requires Python 3; Docker is required only in image mode.
"""
import argparse
import json
import re
import struct
import subprocess
import sys
import tempfile
from pathlib import Path, PurePosixPath


class Mismatch(Exception):
    """A structural contract violation was observed."""


class Unverified(Exception):
    """The required evidence could not be collected."""


def elf_amd64(path):
    """Read the ELF64 identification/header only; do not execute the file."""
    try:
        with Path(path).open("rb") as binary:
            header = binary.read(64)
            binary.seek(0, 2)
            size = binary.tell()
    except OSError as exc:
        raise Unverified(f"Cannot read binary: {exc}") from exc
    if len(header) < 64 or header[:4] != b"\x7fELF":
        raise Mismatch("Expected complete ELF64 header; file is not a verified ELF64 executable")
    if header[4] != 2 or header[5] != 1 or header[6] != 1:
        raise Mismatch("Expected 64-bit little-endian ELF version 1")
    e_type, machine, version = struct.unpack_from("<HHI", header, 16)
    if machine != 62:
        raise Mismatch(f"ELF e_machine={machine}; expected 62 (x86-64)")
    if e_type not in (2, 3) or version != 1:
        raise Mismatch("Expected ELF executable/PIE (ET_EXEC or ET_DYN), version 1")
    phoff = struct.unpack_from("<Q", header, 32)[0]
    ehsize, phentsize, phnum = struct.unpack_from("<HHH", header, 52)
    if phnum == 0xffff:
        raise Unverified("Extended ELF program-header numbering; inspect with readelf")
    if ehsize != 64 or phentsize != 56 or not phnum or phoff < 64 or phoff + phentsize * phnum > size:
        raise Mismatch("ELF executable does not have a complete, valid-size program-header table")
    # ELF header alone establishes machine/class, not Linux, GOAMD64 level,
    # dynamic dependencies, or that a PIE/shared object is the app entrypoint.
    return {"format": "ELF64 little-endian", "e_machine": machine, "machine": "x86-64", "e_type": e_type}


def docker(*args):
    try:
        result = subprocess.run(
            ["docker", *args], capture_output=True, text=True,
            timeout=120, check=False,
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise Unverified(f"Docker command {args[0]} unavailable or timed out: {exc}") from exc
    if result.returncode:
        # Don't dump arbitrary environment/config/secret text from a failed command.
        raise Unverified(f"Docker command {args[0]} exited {result.returncode}; inspect locally")
    return result.stdout.strip()


def image_amd64(image):
    if not image or image.startswith("-"):
        raise Unverified("Provide a local image name, digest or ID (not an option)")
    try:
        row = json.loads(docker("image", "inspect", "--format",
                                "[{{json .Os}},{{json .Architecture}},{{json .Id}}]", image))
        if not isinstance(row, list) or len(row) != 3 or any(not isinstance(v, str) for v in row):
            raise ValueError("expected OS, architecture and immutable ID")
        os_name, arch, image_id = row
    except (ValueError, TypeError, KeyError) as exc:
        raise Unverified("Cannot parse exactly one local image inspection record") from exc
    if not os_name or not arch:
        raise Unverified("Image inspection did not contain OS and architecture")
    if (os_name, arch) != ("linux", "amd64"):
        raise Mismatch(f"Image platform is {os_name}/{arch}; expected linux/amd64")
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", image_id):
        raise Unverified("Image inspection did not return a usable immutable image ID")
    return image_id


def verify_image(image, binary_path):
    path = PurePosixPath(binary_path)
    if (not path.is_absolute() or path == PurePosixPath("/") or ".." in path.parts
            or "\x00" in binary_path or "\n" in binary_path or "\r" in binary_path):
        raise Unverified("Provide the actual absolute executable path inside the image")
    image_id = image_amd64(image)
    container_id = None
    try:
        # Explicit entrypoint avoids needing a shell, and create never runs it.
        # Use the inspected immutable local ID instead of the mutable input tag.
        container_id = docker("create", "--pull=never", "--platform", "linux/amd64",
                              "--network", "none", "--entrypoint", str(path), image_id)
        if not re.fullmatch(r"[0-9a-f]{12,64}", container_id):
            raise Unverified("Unexpected temporary container ID; cannot safely inspect or clean it")
        with tempfile.TemporaryDirectory(prefix="verify-amd64-") as directory:
            binary = Path(directory) / "app"
            docker("cp", "-L", f"{container_id}:{path}", str(binary))
            if not binary.is_file():
                raise Unverified("Copied target is not a regular file")
            details = elf_amd64(binary)
        return {"image_id": image_id, "image_platform": "linux/amd64",
                "binary_path_in_image": str(path), "elf": details}
    finally:
        if container_id and re.fullmatch(r"[0-9a-f]{12,64}", container_id):
            try:
                # Remove only the probe and its anonymous volumes; no global cleanup.
                docker("rm", "-v", container_id)
            except Unverified as exc:
                raise Unverified(f"Could not clean temporary container {container_id}: {exc}") from exc


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    scope = parser.add_mutually_exclusive_group(required=True)
    scope.add_argument("--elf", type=Path, help="check a local ELF file only")
    scope.add_argument("--image", help="inspect a local Docker image and its shipped ELF")
    parser.add_argument("--binary-path", help="actual absolute executable path in the image")
    args = parser.parse_args()
    if bool(args.image) != bool(args.binary_path):
        parser.error("--image and --binary-path must be supplied together; --elf checks only a file")
    try:
        if args.elf is not None:
            details = {"local_elf": str(args.elf), "elf": elf_amd64(args.elf)}
        else:
            details = verify_image(args.image, args.binary_path)
    except Mismatch as exc:
        print(json.dumps({"status": "FAIL", "reason": str(exc)}), file=sys.stderr)
        return 1
    except Unverified as exc:
        print(json.dumps({"status": "NOT VERIFIED", "reason": str(exc)}), file=sys.stderr)
        return 2
    print(json.dumps({"status": "PASS", "scope": "structural platform/ELF checks only",
                      **details,
                      "not_verified": ["Linux behavior of ELF", "Go build settings/CPU ISA",
                                       "native ABI and dependency compatibility",
                                       "runtime behavior/performance", "registry manifest"]}, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
