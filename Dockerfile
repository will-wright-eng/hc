# Built by goreleaser (dockers_v2), not `docker build .`: the context holds the
# prebuilt binary at $TARGETPLATFORM/hc and no source.
FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

# A bind-mounted repo is usually owned by a uid other than the container's, which
# git rejects as "dubious ownership" unless the directory is marked safe.
RUN apk add --no-cache git \
    && git config --system --add safe.directory '*'

ARG TARGETPLATFORM
COPY $TARGETPLATFORM/hc /usr/local/bin/hc

WORKDIR /repo
ENTRYPOINT ["hc"]
