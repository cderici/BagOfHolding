# The Depot image: one static binary on a distroless base, running as the
# unprivileged user 65532. The page's bundle is built by esbuild as a Go
# tool, so the build needs no Node.
FROM golang:1.27.4-trixie@sha256:0265811751813d84b20ece57dc7af6c2f9832595c5e8dc3d138f05aca9f9bf28 AS build
ENV CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN make build

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /src/depot /depot
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/depot"]
CMD ["serve"]
