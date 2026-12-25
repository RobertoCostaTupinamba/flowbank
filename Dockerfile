# Um alvo por serviço. Cada imagem final tem só o binário dele, chamado flowbank, sem shell nem sistema.

FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go telemetry off && go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/core ./cmd/provider ./cmd/audit ./cmd/risk ./cmd/gate
# O volume novo herda o modo da pasta da imagem. O usuário só é escolhido na subida, então qualquer um grava.
RUN install -d -m 1777 /rootfs/data

FROM node:24.22.1-trixie-slim@sha256:89c5244bc22a9bc3287d89ebc7e49b9cb5bb84cd40e6175ac3421d5a9f68b95a AS web
WORKDIR /src
COPY web/package.json web/package-lock.json web/.npmrc ./
COPY web/app/package.json app/
COPY web/admin/package.json admin/
COPY web/shared/package.json shared/
RUN npm ci --no-audit
COPY web/ ./
RUN npm run build

FROM scratch AS core
COPY --from=build /out/core /usr/bin/flowbank
USER 1000:1000

FROM core AS core-api
COPY --from=web /src/app/dist /web

FROM core AS core-admin
COPY --from=web /src/admin/dist /web

FROM scratch AS provider
COPY --from=build /out/provider /usr/bin/flowbank
COPY --from=build /rootfs/ /
USER 1000:1000

FROM scratch AS audit
COPY --from=build /out/audit /usr/bin/flowbank
USER 1000:1000

FROM scratch AS risk
COPY --from=build /out/risk /usr/bin/flowbank
COPY --from=build /rootfs/ /
USER 1000:1000

FROM scratch AS gate
COPY --from=build /out/gate /usr/bin/flowbank
USER 1000:1000

# A imagem oficial não tem /data, e o Docker criaria o volume só para o root.
FROM nats:2.15.4@sha256:a12897667ebef56d372cf2d3cc18bdea3491c1af362e641e28668f71e83fe23d AS nats
COPY --from=build /rootfs/ /
USER 1000:1000
