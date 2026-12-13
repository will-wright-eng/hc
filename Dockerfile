# Built by goreleaser (dockers_v2), not `docker build .`: the context holds the
# prebuilt binary at $TARGETPLATFORM/hc and no source.
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

# A bind-mounted repo is usually owned by a uid other than the container's, which
# git rejects as "dubious ownership" unless the directory is marked safe.
RUN apk add --no-cache git \
    && git config --system --add safe.directory '*'

ARG TARGETPLATFORM
COPY $TARGETPLATFORM/hc /usr/local/bin/hc

WORKDIR /repo
ENTRYPOINT ["hc"]
