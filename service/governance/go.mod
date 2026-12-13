module github.com/flylib/go-micro/service/governance

go 1.26.0

require (
	github.com/flylib/go-micro v0.0.0-20261111105112-8b5dae7ea07c
	github.com/flylib/go-micro/service/grpc v0.0.0-20261111105112-8b5dae7ea07c
	github.com/flylib/go-micro/wrapper/deadline v0.0.0-20261111105112-8b5dae7ea07c
	github.com/flylib/go-micro/wrapper/logging v0.0.0-20261111105112-8b5dae7ea07c
	github.com/flylib/go-micro/wrapper/monitoring/prometheus v0.0.0-20261111105112-8b5dae7ea07c
	github.com/flylib/go-micro/wrapper/trace/opentelemetry v0.0.0-20261111105112-8b5dae7ea07c
	github.com/prometheus/client_golang v1.21.1
	go.opentelemetry.io/otel v1.35.0
	go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc v1.35.0
	go.opentelemetry.io/otel/sdk v1.35.0
	go.opentelemetry.io/otel/trace v1.35.0
	go.opentelemetry.io/proto/otlp v1.5.0
	google.golang.org/grpc v1.71.1
)

require (
	dario.cat/mergo v1.0.2 // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/bitly/go-simplejson v0.5.0 // indirect
	github.com/cenkalti/backoff/v4 v4.3.0 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/cpuguy83/go-md2man/v2 v2.0.5 // indirect
	github.com/flylib/go-micro/client/grpc v0.0.0-20261111105112-8b5dae7ea07c // indirect
	github.com/flylib/go-micro/server/grpc v0.0.0-20261111105112-8b5dae7ea07c // indirect
	github.com/fsnotify/fsnotify v1.6.0 // indirect
	github.com/go-logr/logr v1.4.2 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/golang/protobuf v1.5.4 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/grpc-ecosystem/grpc-gateway/v2 v2.26.1 // indirect
	github.com/miekg/dns v1.1.50 // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/oxtoacart/bpool v0.0.0-20190530202638-03653db5a59c // indirect
	github.com/patrickmn/go-cache v2.1.0+incompatible // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/prometheus/client_model v0.6.1 // indirect
	github.com/prometheus/common v0.63.0 // indirect
	github.com/prometheus/procfs v0.16.0 // indirect
	github.com/russross/blackfriday/v2 v2.1.0 // indirect
	github.com/urfave/cli/v2 v2.27.6 // indirect
	github.com/xrash/smetrics v0.0.0-20240521201337-686a1a2994c1 // indirect
	go.etcd.io/bbolt v1.4.0 // indirect
	go.opentelemetry.io/auto/sdk v1.1.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace v1.35.0 // indirect
	go.opentelemetry.io/otel/metric v1.35.0 // indirect
	golang.org/x/mod v0.24.0 // indirect
	golang.org/x/net v0.38.0 // indirect
	golang.org/x/sync v0.13.0 // indirect
	golang.org/x/sys v0.32.0 // indirect
	golang.org/x/text v0.24.0 // indirect
	golang.org/x/tools v0.31.0 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20250324211829-b45e905df463 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20250324211829-b45e905df463 // indirect
	google.golang.org/protobuf v1.36.6 // indirect
)

replace github.com/flylib/go-micro => ../..

replace github.com/flylib/go-micro/client/grpc => ../../client/grpc

replace github.com/flylib/go-micro/server/grpc => ../../server/grpc

replace github.com/flylib/go-micro/service/grpc => ../../service/grpc

replace github.com/flylib/go-micro/wrapper/deadline => ../../wrapper/deadline

replace github.com/flylib/go-micro/wrapper/logging => ../../wrapper/logging

replace github.com/flylib/go-micro/wrapper/monitoring/prometheus => ../../wrapper/monitoring/prometheus

replace github.com/flylib/go-micro/wrapper/trace/opentelemetry => ../../wrapper/trace/opentelemetry
