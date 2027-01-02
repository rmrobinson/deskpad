module github.com/rmrobinson/deskpad

go 1.26.12

require (
	github.com/Luzifer/streamdeck v1.7.2
	github.com/disintegration/gift v1.2.1
	github.com/godbus/dbus v4.1.0+incompatible
	github.com/golang/freetype v0.0.0-20170609003504-e2365dfdc4a0
	github.com/google/uuid v1.6.0
	github.com/gorilla/websocket v1.5.3
	github.com/lawl/pulseaudio v0.0.0-20220626105240-976bed5e247c
	github.com/muka/go-bluetooth v0.0.0-20240701044517-04c4f09c514e
	github.com/rmrobinson/go-mpris v0.0.1
	github.com/rmrobinson/house v0.0.0-20261003024013-7d0693637efe
	github.com/rmrobinson/timebox v0.0.0-20251230134523-2105608e9a96
	github.com/rmrobinson/weather-server v0.0.0-20260613201254-86bb87cdfd2e
	github.com/spf13/viper v1.21.0
	github.com/zmb3/spotify/v2 v2.4.3
	golang.org/x/image v0.49.0
	golang.org/x/oauth2 v0.38.0
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260921155816-b14227669459
	google.golang.org/grpc v1.86.0
)

// github.com/rmrobinson/house builds its api/* packages' Go code via Bazel
// rather than committing it, so plain `go build` can't fetch it from the
// module proxy. ./housepb vendors the generated code for the packages
// deskpad needs (api, api/command, api/device, api/trait); regenerate it
// with scripts/gen-housepb.sh when the upstream .proto files change.
replace github.com/rmrobinson/house => ./housepb

require (
	github.com/disintegration/imaging v1.6.2 // indirect
	github.com/fatih/structs v1.1.0 // indirect
	github.com/fsnotify/fsnotify v1.9.0 // indirect
	github.com/go-viper/mapstructure/v2 v2.4.0 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/pelletier/go-toml/v2 v2.2.4 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/sagikazarmark/locafero v0.11.0 // indirect
	github.com/sirupsen/logrus v1.9.4 // indirect
	github.com/sourcegraph/conc v0.3.1-0.20240121214520-5f936abd7ae8 // indirect
	github.com/spf13/afero v1.15.0 // indirect
	github.com/spf13/cast v1.10.0 // indirect
	github.com/spf13/pflag v1.0.10 // indirect
	github.com/sstallion/go-hid v0.14.1 // indirect
	github.com/subosito/gotenv v1.6.0 // indirect
	go.yaml.in/yaml/v3 v3.0.4 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)
