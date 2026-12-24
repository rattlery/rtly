"""Write the winget manifests of one rtly release.

python make_winget.py VERSION ZIP [ZIP ...] --date YYYY-MM-DD [--url BASE] [--out DIR]
python make_winget.py VERSION --draft [--out DIR]

ZIP is a released Windows zip under its release file name, one per architecture.
--url replaces the folder the zips are downloaded from.
--draft writes a zero hash and no date, for a version that is not released yet.
"""

import argparse
import datetime
import hashlib
import pathlib
import struct
import sys
import zipfile

SCHEMA = "1.28.0"
REPO = "https://github.com/rattlery/rtly"
SITE = "https://rattlery.dev"
MACHINES = {0x8664: "x64", 0xAA64: "arm64"}


def architecture(path):
    with zipfile.ZipFile(path) as archive:
        if "rtly.exe" not in archive.namelist():
            sys.exit(f"{path}: rtly.exe is not at the top of the zip")
        program = archive.read("rtly.exe")
    if program[:2] != b"MZ":
        sys.exit(f"{path}: rtly.exe is not a Windows program")
    header = struct.unpack_from("<I", program, 0x3C)[0]
    signature, machine = struct.unpack_from("<4sH", program, header)
    if signature != b"PE\0\0" or machine not in MACHINES:
        sys.exit(f"{path}: rtly.exe is for an unknown processor")
    return MACHINES[machine]


def main():
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("version")
    parser.add_argument("zips", nargs="*", type=pathlib.Path)
    parser.add_argument("--date", type=datetime.date.fromisoformat)
    parser.add_argument("--url")
    parser.add_argument("--out", type=pathlib.Path)
    parser.add_argument("--draft", action="store_true")
    args = parser.parse_args()
    if args.draft == bool(args.zips) or args.draft == bool(args.date):
        parser.error("give the released zips and --date, or --draft alone")

    version = args.version
    base = args.url or f"{REPO}/releases/download/v{version}"
    if args.draft:
        found = {"x64": ("rtly_windows_amd64.zip", f"'{'0' * 64}'")}
    else:
        found = {}
        for path in args.zips:
            arch = architecture(path)
            if arch in found:
                sys.exit(f"{path}: a second zip for {arch}")
            found[arch] = (path.name, hashlib.sha256(path.read_bytes()).hexdigest().upper())

    installers = "".join(
        f"- Architecture: {arch}\n  InstallerUrl: {base}/{name}\n  InstallerSha256: {sha}\n"
        for arch, (name, sha) in sorted(found.items(), reverse=True)
    )
    date = f"ReleaseDate: {args.date}\n" if args.date else ""

    bodies = {
        ("Rattlery.rtly.yaml", "version"): "DefaultLocale: en-US\n",
        ("Rattlery.rtly.installer.yaml", "installer"): f"""InstallerType: zip
NestedInstallerType: exe
NestedInstallerFiles:
- RelativeFilePath: rtly.exe
Scope: user
InstallModes:
- silent
- silentWithProgress
InstallerSwitches:
  Silent: self install
  SilentWithProgress: self install
  Interactive: self install
UpgradeBehavior: install
Commands:
- rtly
ProductCode: Rattlery.rtly
AppsAndFeaturesEntries:
- DisplayName: rtly
  Publisher: Rattlery
  ProductCode: Rattlery.rtly
{date}Installers:
{installers}""",
        ("Rattlery.rtly.locale.en-US.yaml", "defaultLocale"): f"""PackageLocale: en-US
Publisher: Rattlery
PublisherUrl: {SITE}
PublisherSupportUrl: {REPO}/issues
PrivacyUrl: {SITE}/privacy
Author: The Rattlery Authors
PackageName: rtly
PackageUrl: {SITE}/install
License: Apache-2.0
LicenseUrl: {REPO}/blob/v{version}/LICENSE
Copyright: Copyright The Rattlery authors. Apache-2.0.
CopyrightUrl: {REPO}/blob/v{version}/LICENSE
ShortDescription: The package manager for Rattle, like pip, uv or cargo.
Description: rtly is the package manager for Rattle. It finds, installs, updates and publishes packages, with a lockfile and an offline cache, and checks every download against a signed public log.
Moniker: rtly
Tags:
- cli
- formal-verification
- package-manager
- proofs
- rattle
ReleaseNotesUrl: {REPO}/releases/tag/v{version}
Documentations:
- DocumentLabel: Getting started
  DocumentUrl: {SITE}/getting-started
- DocumentLabel: Commands
  DocumentUrl: {SITE}/commands
""",
    }

    out = args.out or pathlib.Path(__file__).parent / "manifests/r/Rattlery/rtly" / version
    out.mkdir(parents=True, exist_ok=True)
    for (name, kind), body in bodies.items():
        text = (
            f"# yaml-language-server: $schema=https://aka.ms/winget-manifest.{kind}.{SCHEMA}.schema.json\n\n"
            f"PackageIdentifier: Rattlery.rtly\nPackageVersion: {version}\n{body}"
            f"ManifestType: {kind}\nManifestVersion: {SCHEMA}\n"
        )
        (out / name).write_text(text, encoding="utf-8", newline="\r\n")
    print(out)
    if args.draft:
        print("DRAFT: zero hash and no release date, not ready to send", file=sys.stderr)


if __name__ == "__main__":
    main()
