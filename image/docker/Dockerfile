# Tool container for image/build.sh: partition/filesystem tools plus a
# host-side systemctl (used only with --root, never as init).
ARG DEBIAN_IMAGE=debian:trixie-slim
FROM ${DEBIAN_IMAGE}
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      fdisk util-linux mount e2fsprogs dosfstools mtools xz-utils \
      systemd passwd openssl whois jq ca-certificates coreutils \
 && rm -rf /var/lib/apt/lists/*
