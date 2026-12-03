FROM node:26-alpine@sha256:0b8e30cad39525bc7475b098af04fae90f37a981945a51bc129288087ec9129f AS web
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

FROM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src/backend
COPY backend/ ./
COPY boundary/ ../boundary/
RUN go generate ./internal/boundary
RUN CGO_ENABLED=0 go build -o /out/wisekiosk ./cmd

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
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
