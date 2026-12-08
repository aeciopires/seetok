# Install

<!-- TOC -->

- [Install](#install)
  - [Pick a method](#pick-a-method)
  - [Option 1: release binary](#option-1-release-binary)
  - [Option 2: build from source with make](#option-2-build-from-source-with-make)
    - [Ubuntu](#ubuntu)
    - [macOS](#macos)
    - [Make targets you will use](#make-targets-you-will-use)
  - [Option 3: Docker image from Docker Hub](#option-3-docker-image-from-docker-hub)
    - [Ubuntu with Docker Engine](#ubuntu-with-docker-engine)
    - [macOS with Colima](#macos-with-colima)
  - [Update](#update)
  - [Uninstall](#uninstall)

<!-- TOC -->

## Pick a method

| Method | Best for | Needs |
|--------|----------|-------|
| [Release binary](#option-1-release-binary) | Using seetok, nothing to build | `tar` |
| [Build with make](#option-2-build-from-source-with-make) | Running the code of a branch or contributing | git, GNU make, Docker (or mise with `NATIVE=1`) |
| [Docker image](#option-3-docker-image-from-docker-hub) | Keeping seetok in a container | Docker Engine (Ubuntu) or Colima (macOS) |

Supported systems: Ubuntu 22.04, 24.04 and 26.04, macOS 14 and newer, amd64 and arm64. Windows is not supported.

## Option 1: release binary

```bash
v=1.0.0
os=$(uname -s | tr '[:upper:]' '[:lower:]')                       # linux or darwin
arch=$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')  # amd64 or arm64
base=https://github.com/aeciopires/seetok/releases/download/$v
curl -fsSLO "$base/seetok-$v-$os-$arch.tar.gz"
curl -fsSLO "$base/SHA256SUMS"
grep " seetok-$v-$os-$arch.tar.gz$" SHA256SUMS > sum.txt
sha256sum -c sum.txt 2>/dev/null || shasum -a 256 -c sum.txt   # must print OK
tar -xzf "seetok-$v-$os-$arch.tar.gz"
mkdir -p ~/.local/bin && install -m 0755 "seetok-$v-$os-$arch/seetok" ~/.local/bin/seetok
```

On macOS, remove the quarantine flag once (the 1.0.0 binaries are not notarized): `xattr -d com.apple.quarantine ~/.local/bin/seetok`.

If `seetok` is not found, add `~/.local/bin` to your `PATH` (see the [macOS](#macos) step 3; on Ubuntu it is in the `PATH` after the next login once the folder exists). Then run `seetok`: it prints the address, gives the terminal back and keeps running in the background (logs in `/tmp/seetok.log`, stop it with `seetok stop`). Open the printed address ([getting started](getting-started.md)).

## Option 2: build from source with make

Every target runs in pinned Docker containers by default, so Go does not need to be installed on the host. `make build` compiles for the host system (Linux or macOS) even when Go runs in the Linux container. With `NATIVE=1` the same targets use the tools pinned in `.mise.toml` instead of Docker.

### Ubuntu

1. Install git, make and Docker Engine:

   ```bash
   sudo apt-get update
   sudo apt-get install -y git make ca-certificates
   # Docker Engine: https://docs.docker.com/engine/install/ubuntu/
   sudo usermod -aG docker "$USER"   # log out and in again
   docker run --rm hello-world       # checks that Docker works without sudo
   ```

2. Clone, build, install and run:

   ```bash
   git clone https://github.com/aeciopires/seetok.git
   cd seetok
   git checkout 1.0.0                # or stay on main for the latest code
   make install                      # builds bin/seetok and copies it to ~/.local/bin
   seetok version
   seetok
   ```

To use a system-wide folder instead: `make build && sudo install -m 0755 bin/seetok /usr/local/bin/seetok`.

### macOS

macOS ships GNU make 3.81, which is too old for the Makefile; install GNU make 4 with Homebrew. Docker comes from [Colima](https://github.com/abiosoft/colima), a free runtime that needs no Docker Desktop.

1. Install the tools and start Colima:

   ```bash
   brew install git make colima docker
   colima start --cpu 2 --memory 4 --vm-type vz --mount-type virtiofs
   docker run --rm hello-world       # checks that the docker CLI talks to Colima
   ```

   `--vm-type vz` uses Apple's Virtualization framework (fast file sharing with `virtiofs`). To start Colima at login: `brew services start colima`.

2. Use GNU make as `make` (or call it `gmake`):

   ```bash
   echo 'export PATH="$(brew --prefix)/opt/make/libexec/gnubin:$PATH"' >> ~/.zshrc
   ```

3. Put `~/.local/bin` in your `PATH`:

   ```bash
   echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
   exec zsh
   make --version | head -1          # GNU Make 4.x
   ```

4. Clone the repository **inside your home folder** (Colima shares only `$HOME` and `/tmp/colima` with its VM by default), then build, install and run:

   ```bash
   git clone https://github.com/aeciopires/seetok.git ~/seetok-src
   cd ~/seetok-src
   git checkout 1.0.0                # or stay on main for the latest code
   make install                      # Docker (Colima) builds a darwin binary into bin/, then copies it to ~/.local/bin
   seetok version
   seetok
   ```

   Do not clone into `~/seetok`: that is seetok's data folder.

Without Docker, build with Go from mise: `brew install mise`, `echo 'eval "$(mise activate zsh)"' >> ~/.zshrc`, `mise install`, then `make install NATIVE=1`. Running the macOS-only tests is described in [REQUIREMENTS-macos.md](../REQUIREMENTS-macos.md#running-the-macos-tests-locally).

### Make targets you will use

| Target | What it does |
|--------|--------------|
| `make build` | Builds `bin/seetok` for this host |
| `make install` | `build`, then copies the binary to `$(PREFIX)/bin` (default `PREFIX=~/.local`) |
| `make uninstall` | Removes `$(PREFIX)/bin/seetok`; the catalog in `~/seetok` stays |
| `make run` | Builds and runs `seetok` (collect, serve, print the URL, then run in the background; `./bin/seetok stop` stops it) |
| `make doctor` | Builds and runs `seetok doctor` |
| `make docker-build`, `make docker-run` | Builds the image `seetok:<VERSION>` locally and runs it with `~/.claude` mounted read-only |
| `make help` | Every target |

## Option 3: Docker image from Docker Hub

Image: [`aeciopires/seetok`](https://hub.docker.com/r/aeciopires/seetok), for `linux/amd64` and `linux/arm64`. More options (fixed token, Compose, serving a copied catalog) are in [docker.md](docker.md).

The container cannot see your home folder: mount each tool's folder **read-only** and tell seetok where it is. Remove the lines of the tools you do not use: Docker creates an empty folder (owned by root) for a missing path.

### Ubuntu with Docker Engine

Install Docker Engine as in [Ubuntu](#ubuntu) step 1, then:

```bash
docker pull aeciopires/seetok:1.0.0
docker run -d --name seetok -p 127.0.0.1:8742:8080 \
  -v ~/.claude:/sources/claude:ro \
  -v ~/.local/share/opencode:/sources/opencode:ro \
  -v ~/.config/Cursor:/sources/cursor:ro \
  -e SEETOK_CLAUDE_PATHS=/sources/claude \
  -e SEETOK_OPENCODE_PATHS=/sources/opencode \
  -e SEETOK_CURSOR_PATHS=/sources/cursor \
  -e SEETOK_NO_DEFAULT_PATHS=1 \
  -v seetok-data:/data \
  aeciopires/seetok:1.0.0
docker logs seetok                 # Dashboard: http://127.0.0.1:8080/#token=...
```

Open the printed address with the port you published: `http://127.0.0.1:8742/#token=...`.

### macOS with Colima

1. Install and start Colima as in [macOS](#macos) step 1 (`brew install colima docker`, `colima start ...`). On Apple silicon, Docker pulls the `linux/arm64` image; on Intel, `linux/amd64`.

2. Run the image. On macOS, Cursor (and possibly OpenCode) keep their data under `~/Library/Application Support`; quote these paths because of the space:

   ```bash
   docker pull aeciopires/seetok:1.0.0
   docker run -d --name seetok -p 127.0.0.1:8742:8080 \
     -v ~/.claude:/sources/claude:ro \
     -v ~/.local/share/opencode:/sources/opencode:ro \
     -v "$HOME/Library/Application Support/Cursor":/sources/cursor:ro \
     -e SEETOK_CLAUDE_PATHS=/sources/claude \
     -e SEETOK_OPENCODE_PATHS=/sources/opencode \
     -e SEETOK_CURSOR_PATHS=/sources/cursor \
     -e SEETOK_NO_DEFAULT_PATHS=1 \
     -v seetok-data:/data \
     aeciopires/seetok:1.0.0
   docker logs seetok               # Dashboard: http://127.0.0.1:8080/#token=...
   ```

   If your OpenCode data is in `~/Library/Application Support/opencode` instead, mount `"$HOME/Library/Application Support/opencode":/sources/opencode:ro`. `seetok doctor` lists what was found: `docker exec seetok /seetok doctor`.

3. Open `http://127.0.0.1:8742/#token=...` (the token from `docker logs`, the port you published). Colima forwards the loopback port from its VM to your Mac.

Notes for Colima:

- Only folders under `$HOME` (and `/tmp/colima`) are visible to containers by default. To mount a folder elsewhere, add it to `mounts:` with `colima stop && colima start --edit`.
- The `seetok-data` volume lives inside the Colima VM: `colima delete` erases it with the VM. Copy the catalog to your Mac first: `docker cp seetok:/data ~/seetok-docker-backup` (restore it later with `serve`, see [docker.md](docker.md#run)).
- After `colima stop` or a reboot, run `colima start`, then `docker start seetok`. The session token changes at every start: read it again with `docker logs seetok`.
- In the container seetok stays in the foreground and logs to stdout, so `docker logs seetok` shows its logs (only errors by default; add `-e SEETOK_LOG_LEVEL=info` for more).

## Update

- **Binary**: download the new archive, or `git pull && git checkout <version> && make install`.
- **Docker**: `docker pull aeciopires/seetok:<version>`, then `docker rm -f seetok` and run it again with the new tag. The `seetok-data` volume keeps the catalog.

## Uninstall

```bash
seetok stop                        # stop the background process first
make uninstall                     # or: rm ~/.local/bin/seetok
docker rm -f seetok && docker volume rm seetok-data   # Docker only
seetok catalog delete              # optional, before removing the binary: erases seetok's history
```

seetok never changes the AI tools' files, so nothing else needs cleaning. Deleting `~/seetok` also removes the catalog.
