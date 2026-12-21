# The qa container: the repository's Go image, which the command passes as GO_IMAGE, with the Docker CLI and its
# Compose and Buildx plugins, so the qa inside starts its stacks as siblings through the host's Docker socket. The CLI's
# major follows Docker Desktop's engine.
ARG GO_IMAGE
FROM docker:29.10.1-cli@sha256:960ff7847fdf81be967b26b92fb38d89a2c887452d9c4e235e82b39737183967 AS docker
FROM ${GO_IMAGE}
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins /usr/local/libexec/docker/cli-plugins
