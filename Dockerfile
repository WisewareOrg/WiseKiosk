FROM node:26-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS web
WORKDIR /src
COPY frontend/ frontend/
COPY boundary/ boundary/
RUN npm --prefix frontend ci
RUN cd frontend && node_modules/.bin/orval
RUN frontend/node_modules/.bin/json2ts --input frontend/src/config/schema.json --output frontend/src/config/types.ts --additionalProperties false
RUN frontend/node_modules/.bin/vite build frontend
# vite copies frontend/public/ into dist/, the gitignored local config.json with it; where a
# deployment's configuration comes from instead is ADR 0021 rev 4's and ADR 0020 rev 6's.
RUN rm -f frontend/dist/config.json

FROM golang:1.27-alpine@sha256:cf2fc05a29c7c40e7e14c6528ed5ca016d2b82daa1104c8004d9679589c7ed4d AS build
WORKDIR /src/backend
COPY backend/ ./
COPY boundary/ ../boundary/
RUN go generate ./internal/boundary
RUN CGO_ENABLED=0 go build -o /out/wisekiosk ./cmd

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
RUN apk upgrade --no-cache
# Why the image carries trust anchors is docs/ARCHITECTURE.md § Deployment's.
RUN apk add --no-cache ca-certificates
RUN adduser -D -u 10001 kiosk
COPY --from=build /out/wisekiosk /usr/local/bin/wisekiosk
COPY --from=web /src/frontend/dist /srv/kiosk
USER kiosk
EXPOSE 8080
# The alpine base's busybox wget; -T bounds a wedged process at two seconds (ADR 0020 rev 6).
HEALTHCHECK CMD ["wget", "-q", "-T", "2", "-O", "/dev/null", "http://localhost:8080/healthz"]
ENTRYPOINT ["/usr/local/bin/wisekiosk", "-static-root", "/srv/kiosk"]
