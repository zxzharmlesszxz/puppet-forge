FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

ARG OPENVOX9_PACKAGE_VERSION

ADD --checksum=sha256:e76adb0f91a8a8029b3997229189236798541970c787f59176a1d843283ac487 https://apt.voxpupuli.org/openvox9-release-debian13.deb /tmp/openvox-release.deb

RUN test -n "${OPENVOX9_PACKAGE_VERSION}" \
    && apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && apt-get install -y --no-install-recommends /tmp/openvox-release.deb \
    && apt-get update \
    && apt-get install -y --no-install-recommends "openvox-agent=${OPENVOX9_PACKAGE_VERSION}" \
    && rm -rf /var/lib/apt/lists/* /tmp/openvox-release.deb

ENV PATH="/opt/puppetlabs/bin:/opt/puppetlabs/puppet/bin:${PATH}"
USER 10001:10001
ENTRYPOINT ["/opt/puppetlabs/bin/puppet"]
