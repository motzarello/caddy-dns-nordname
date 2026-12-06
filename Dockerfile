# Caddy with the NordName DNS module.
#
# The module is built from the files in this directory, so the image always
# contains the code of the commit it was built from.
#
#   docker build --build-arg CADDY_VERSION=2.11.9 -t caddy-dns-nordname .

ARG CADDY_VERSION=2.11.9

# The builder runs on the machine doing the build and cross-compiles for the
# target platform, so multi-architecture builds need no emulation.
FROM --platform=$BUILDPLATFORM caddy:${CADDY_VERSION}-builder AS builder
ARG TARGETOS
ARG TARGETARCH
COPY . /src/caddy-dns-nordname
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    xcaddy build --with github.com/motzarello/caddy-dns-nordname=/src/caddy-dns-nordname

FROM caddy:${CADDY_VERSION}
COPY --from=builder /usr/bin/caddy /usr/bin/caddy
