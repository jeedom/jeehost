ARG DEBIAN_VERSION=13
FROM debian:${DEBIAN_VERSION}-slim
ARG DEBIAN_VERSION
ENV container=docker
RUN if [ "$DEBIAN_VERSION" = "11" ]; then \
      sed -i 's|deb.debian.org/debian-security|archive.debian.org/debian-security|g' /etc/apt/sources.list; \
    fi \
    && apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends systemd systemd-sysv curl ca-certificates python3 \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
