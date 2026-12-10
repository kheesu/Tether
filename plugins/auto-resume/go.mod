module github.com/kheesu/tether/plugins/auto-resume

go 1.27.4

require (
	github.com/kheesu/tether/server v0.0.0
	google.golang.org/protobuf v1.36.12
)

require (
	connectrpc.com/connect/v2 v2.0.2 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

replace github.com/kheesu/tether/server => ../../server
