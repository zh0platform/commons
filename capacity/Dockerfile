# The load generator: k6 with the server-sent-event client capacity/lib/streams.js needs, and the k6 modules at
# /capacity/lib. A product builds it with this folder of the commons version its go.mod requires as the context, mounts
# its scenarios read-only at /capacity/scenarios (they import ../lib/steps.js) and keeps the container running
# (lib/README.md). No tool sees these pins: they are on the README's list checked by hand before a release, and the k6
# version stands in both the build and the base image.
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
RUN --mount=type=cache,target=/root/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
	go run go.k6.io/xk6/cmd/xk6@v1.5.1 build v2.4.0 --output /k6 --with github.com/phymbert/xk6-sse@v0.2.1
FROM grafana/k6:2.4.0@sha256:d41bb79cd8de5a7ad619b53570e3712633e8bff0937010a5c6c57a4747e7a276
# A missing extension fails the run instead of fetching another k6 from Grafana's build service.
ENV K6_AUTO_EXTENSION_RESOLUTION=false
COPY --from=build /k6 /usr/bin/k6
COPY lib/*.js /capacity/lib/
