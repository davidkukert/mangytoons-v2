FROM --platform=$BUILDPLATFORM oven/bun:1-alpine AS panel
WORKDIR /src/panel
COPY panel/package.json panel/bun.lock ./
RUN bun install --frozen-lockfile
COPY panel/ ./
RUN mkdir -p ../internal/web/static && bun run check && bun run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=panel /src/internal/web/static/panel.js internal/web/static/panel.js
# Sem nodynamic, o conversor de WebP procura uma libwebp do sistema, e o binário não abre nesta imagem final.
ENV GOFLAGS=-tags=nodynamic
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /mangytoons ./cmd/mangytoons

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /mangytoons /mangytoons
EXPOSE 8080
HEALTHCHECK --interval=30s --start-period=15s CMD ["/mangytoons", "healthcheck"]
ENTRYPOINT ["/mangytoons"]
CMD ["serve"]
