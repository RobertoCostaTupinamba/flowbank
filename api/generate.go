// Package api guarda as cópias de trabalho dos contratos aprovados e gera o código a partir delas.
package api

//go:generate go tool oapi-codegen -generate types,std-http-server,strict-server -package appapi -o ../core/internal/appapi/gen.go app.openapi.yaml
//go:generate go tool oapi-codegen -generate types,std-http-server,strict-server -package adminapi -o ../core/internal/adminapi/gen.go admin.openapi.yaml
//go:generate go tool oapi-codegen -generate types,std-http-server,strict-server -package providerapi -o ../provider/internal/providerapi/gen.go provider.openapi.yaml
//go:generate go tool oapi-codegen -generate types,client -package providerclient -o ../core/internal/deposits/providerclient/gen.go provider.openapi.yaml
//go:generate go tool oapi-codegen -generate types,client -package providerclient -o ../audit/internal/providerclient/gen.go provider.openapi.yaml
