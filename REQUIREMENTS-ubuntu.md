# Requirements on Ubuntu

<!-- TOC -->

- [Requirements on Ubuntu](#requirements-on-ubuntu)
  - [Docker and make](#docker-and-make)
  - [mise](#mise)
  - [Check](#check)

<!-- TOC -->

Supported: Ubuntu 22.04, 24.04 and 26.04 on amd64 and arm64. Common requirements are in [REQUIREMENTS.md](REQUIREMENTS.md).

## Docker and make

```bash
sudo apt-get update
sudo apt-get install -y make git ca-certificates
# Docker Engine: https://docs.docker.com/engine/install/ubuntu/
sudo usermod -aG docker "$USER"   # log out and in again
```

The race detector needs cgo; it runs inside the pinned golang image, so no C compiler is needed on the host.

## mise

```bash
curl https://mise.run | sh
echo 'eval "$(~/.local/bin/mise activate bash)"' >> ~/.bashrc
```

## Check

```bash
make install-deps
make check-deps
```
