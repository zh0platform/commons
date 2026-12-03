# The qa container: the repository's Go image, which the command passes as GO_IMAGE, with the Docker CLI and its
# Compose and Buildx plugins, so the qa inside starts its stacks as siblings through the host's Docker socket. The CLI's
# major follows Docker Desktop's engine.
ARG GO_IMAGE
FROM docker:29.10.1-cli@sha256:4e60c31615e83523afbb59773b25d055c0da9edcd5f80a4c6a6eebad49de1a25 AS docker
FROM ${GO_IMAGE}
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins /usr/local/libexec/docker/cli-plugins
