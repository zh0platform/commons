# The qa container: the repository's Go image, which the command passes as GO_IMAGE, with the Docker CLI and its
# Compose and Buildx plugins, so the qa inside starts its stacks as siblings through the host's Docker socket. The CLI's
# major follows Docker Desktop's engine.
ARG GO_IMAGE
FROM docker:29.10.2-cli@sha256:cc8dfc3346c62e18fef4a763004e6a4a09edbe23c2796b5a531bc416fea27439 AS docker
FROM ${GO_IMAGE}
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins /usr/local/libexec/docker/cli-plugins
