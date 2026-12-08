# Requirements on macOS

<!-- TOC -->

- [Requirements on macOS](#requirements-on-macos)
  - [Supported versions](#supported-versions)
  - [Tools](#tools)
  - [Running the macOS tests locally](#running-the-macos-tests-locally)
  - [Gatekeeper](#gatekeeper)

<!-- TOC -->

Common requirements are in [REQUIREMENTS.md](REQUIREMENTS.md).

## Supported versions

macOS 14 (Sonoma) and newer, on Apple silicon (arm64) and Intel (amd64).

## Tools

```bash
brew install make git mise colima docker
colima start --cpu 2 --memory 4 --vm-type vz --mount-type virtiofs   # or Docker Desktop / OrbStack
echo 'export PATH="$(brew --prefix)/opt/make/libexec/gnubin:$PATH"' >> ~/.zshrc
echo 'eval "$(mise activate zsh)"' >> ~/.zshrc
exec zsh
make install-deps
```

macOS ships GNU make 3.81 as `make`, too old for the Makefile; the `gnubin` line above makes Homebrew's GNU make 4 the `make` (otherwise call it `gmake`). With Colima, keep the repository under `$HOME`: Colima shares only `$HOME` and `/tmp/colima` with containers by default. Installing seetok step by step: [docs/install.md](docs/install.md#macos).

## Running the macOS tests locally

CI has **no macOS runners** (decision D10): darwin binaries are cross-compiled, and the macOS-specific behavior (paths under `~/Library`, `stat` fields) is tested by people who use macOS:

```bash
make test-platform NATIVE=1
make test NATIVE=1
```

Please report the result (and `seetok doctor` output on your machine) in an issue. The macOS paths of OpenCode (R4) and Cursor (R7) are covered only by unit tests with a fake home and were not checked on a real Mac before 1.0.0; your report moves them from **probed** to **community-verified** in the [compatibility matrix](docs/collectors/compatibility.md#by-operating-system).

## Gatekeeper

Release binaries are not notarized in 1.0.0. After checking `SHA256SUMS`, remove the quarantine flag once:

```bash
xattr -d com.apple.quarantine ./seetok
```
