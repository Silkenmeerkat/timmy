# Timmy as a GitHub Action: a static binary (CGO_ENABLED=0) on distroless.
#
#   docker build -t timmy .                       # the action image (last stage)
#   docker build --target nonroot -t timmy .      # the same binary as uid 65532
#   docker run --rm timmy version
#
# Why the action stage runs as root: the runner mounts the workspace owned by
# its own user and runs Docker actions as the image's default user. A non-root
# container user cannot write the reports or state into it (and the runner could
# not read them back), which is how GitHub's own guidance for Docker actions
# reads. The binary only reads your plan and writes reports; it never calls
# anything but GitHub's comments API. Use the nonroot target anywhere else.

FROM golang:1.26 AS build
ARG VERSION=dev
ARG COMMIT=none
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath \
      -ldflags "-s -w -X github.com/Silkenmeerkat/timmy/internal/version.Version=${VERSION} -X github.com/Silkenmeerkat/timmy/internal/version.Commit=${COMMIT}" \
      -o /out/timmy ./cmd/timmy

FROM gcr.io/distroless/static-debian12:nonroot AS nonroot
COPY --from=build /out/timmy /timmy
USER 65532:65532
ENTRYPOINT ["/timmy"]
CMD ["--help"]

FROM gcr.io/distroless/static-debian12 AS action
COPY --from=build /out/timmy /timmy
ENTRYPOINT ["/timmy"]
CMD ["action"]
