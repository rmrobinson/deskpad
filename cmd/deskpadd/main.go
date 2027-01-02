package main

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sdeck "github.com/Luzifer/streamdeck"
	"github.com/godbus/dbus"
	"github.com/lawl/pulseaudio"
	"github.com/muka/go-bluetooth/bluez/profile/adapter"
	"github.com/rmrobinson/deskpad"
	"github.com/rmrobinson/deskpad/ui"
	"github.com/rmrobinson/deskpad/ui/controllers"
	"github.com/rmrobinson/deskpad/ui/screens"
	houseapi "github.com/rmrobinson/house/api"
	"github.com/rmrobinson/timebox"
	tbbt "github.com/rmrobinson/timebox/bluetooth"
	weatherv1 "github.com/rmrobinson/weather-server/proto/weather/v1"
	"github.com/spf13/viper"
	"github.com/zmb3/spotify/v2"
	"golang.org/x/oauth2"
	"google.golang.org/grpc"
)

// houseRoomConfig is one entry of the house.rooms config list: the room to
// display and (optionally) the label to show for it, since the house
// service's Room.Config.name isn't fetched until the controller connects.
type houseRoomConfig struct {
	RoomID string `mapstructure:"room-id"`
	Label  string `mapstructure:"label"`
}

func configureSpotifyClient(ctx context.Context, tokenFilePath string) *spotify.Client {
	tokenFile, err := os.ReadFile(tokenFilePath)
	var token *oauth2.Token

	if err == nil {
		var t oauth2.Token
		err = json.Unmarshal(tokenFile, &t)
		if err == nil {
			token = &t
		} else {
			log.Printf("failed to deserialize token: %s\n", err.Error())
		}

		log.Printf("*** using cached token from %s for spotify client\n", tokenFilePath)
	}

	if token == nil {
		sth := newSpotifyAuthHander(8037)
		token = sth.Token(ctx)

		if token == nil {
			log.Fatalf("unable to get spotify token: %s\n", err.Error())
		}

		tokenStr, err := json.Marshal(token)
		if err != nil {
			log.Fatalf("unable to marshal token to string: %s\n", err.Error())
		}

		err = os.WriteFile(tokenFilePath, tokenStr, 0600)
		if err != nil {
			log.Fatalf("unable to save creds to json file: %s\n", err.Error())
		}

		log.Printf("*** saved spotify token to %s; using new token for spotify client\n", tokenFilePath)
	}

	spc := spotifyClientFromToken(token)

	user, err := spc.CurrentUser(ctx)
	if err != nil {
		log.Fatalf("unable to get spotify current user: %s\n", err.Error())
	}

	log.Printf("spotify user %s\n", user.ID)
	return spc
}

func main() {
	viper.SetConfigName("deskpad")
	viper.SetConfigType("yaml")
	viper.AddConfigPath("$HOME/.deskpad")
	viper.AddConfigPath(".")
	viper.SetDefault("web.addr", ":1337")

	err := viper.ReadInConfig()
	if err != nil {
		log.Fatalf("unable to load config file: %s\n", err.Error())
	}

	var sd *sdeck.Client
	if viper.GetBool("use-streamdeck") {
		// Detect and initialize the Stream Deck
		// No point in continuing if we can't find the right hardware to use.
		sd, err = sdeck.New(sdeck.StreamDeckOriginalV2)
		if err != nil {
			log.Fatalf("unable to initialize stream deck: %s\n", err.Error())
		}
		defer sd.Close()

		serial, err := sd.Serial()
		if err != nil {
			log.Fatalf("unable to get serial number: %s\n", err.Error())
		}
		log.Printf("*** Using stream deck '%s'\n", serial)

		err = sd.ClearAllKeys()
		if err != nil {
			log.Fatalf("error resetting deck - consider unplugging & replugging the stream deck. Details: %s\n", err.Error())
		}
	} else {
		log.Printf("*** Stream Deck disabled\n")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT)
	defer stop()

	// Setup Spotify. This is used as the playlist provider; and if not using the Linux MPRIS interface
	// it will also be used to control media playback.
	spotifyClient := configureSpotifyClient(ctx, "token.json")

	playback, err := loadPlaybackSettings(viper.GetViper())
	if err != nil {
		log.Fatalf("invalid playback configuration: %s\n", err.Error())
	}
	// Logged per key, not as one blanket statement, since playback.connect-device applies to both
	// local and soloist control while playback.mpris-prefix applies to local only.
	for _, key := range playback.Ignored {
		switch key {
		case "playback.connect-device":
			log.Printf("*** %s ignored: it only applies when playback.control is %q or %q\n", key, playbackControlLocal, playbackControlSoloist)
		case "playback.mpris-prefix":
			log.Printf("*** %s ignored: it only applies when playback.control is %q\n", key, playbackControlLocal)
		default:
			log.Printf("*** %s ignored\n", key)
		}
	}
	if playback.Legacy {
		log.Printf("*** use-mpris is deprecated; set 'playback.control: %s' instead\n", playback.Control)
	}

	// soloist.* is read regardless of playback.control so the key-expiry warning in /status keeps
	// working even if playback.control is temporarily switched away from "soloist" (e.g. a rollback).
	soloist, err := loadSoloistSettings(viper.GetViper())
	if err != nil {
		log.Fatalf("invalid soloist configuration: %s\n", err.Error())
	}
	// Only warn when soloist is actually the active control mode - deployments on "local" or
	// "spotify" (the overwhelming majority, including every existing one) have no reason to set
	// soloist.key-issued-on and shouldn't see a warning about it on every startup.
	if playback.Control == playbackControlSoloist && !soloist.KeyIssuedOnSet {
		log.Printf("*** soloist.key-issued-on is not set; deskpad cannot warn before the Soloist API key expires\n")
	}

	var mprisConn *dbus.Conn
	var pulseAudioClient *pulseaudio.Client
	if playback.Control == playbackControlLocal {
		conn, err := dbus.SessionBus()
		if err != nil {
			log.Fatalf("unable to connect to the D-Bus session bus (required for local playback control): %s\n", err.Error())
		}
		defer conn.Close()
		mprisConn = conn

		paClient, err := pulseaudio.NewClient()
		if err != nil {
			log.Fatalf("unable to connect to pulseaudio (required for local playback control): %s\n", err.Error())
		}
		defer paClient.Close()
		pulseAudioClient = paClient
	}

	// Setup weather, if configured
	var wc *controllers.Weather
	if viper.IsSet("weather.addr") {
		wc = controllers.NewWeather(
			viper.GetString("weather.addr"),
			viper.GetBool("weather.use-tls"),
			viper.GetString("weather.ca-cert"),
		)
		go wc.Run(ctx)
	} else {
		log.Printf("no weather address provided, will not check for weather updates")
	}

	// Setup Timebox, if configured
	tbAddr := viper.GetString("timebox.addr")
	var tbc *timebox.Conn
	if len(tbAddr) > 0 {
		viper.SetDefault("timebox.color.red", 0)
		viper.SetDefault("timebox.color.green", 255)
		viper.SetDefault("timebox.color.blue", 66)
		viper.SetDefault("timebox.channel", 4)

		btAddr, err := tbbt.NewAddress(tbAddr)
		if err != nil {
			log.Fatalf("invalid bluetooth address (%s): %s\n", tbAddr, err.Error())
		}

		btChann := viper.GetInt("timebox.channel")
		btConn := &tbbt.Connection{}
		err = btConn.Connect(btAddr, uint8(btChann))
		if err != nil {
			log.Fatalf("unable to connect to bluetooth device: %s\n", err.Error())
		}
		defer btConn.Close()

		tbConn := timebox.NewConn(btConn)
		if err := tbConn.Initialize(); err != nil {
			log.Fatalf("unable to establish connection with timebox: %s\n", err.Error())
		}

		tbConn.SetColor(&timebox.Colour{
			R: byte(viper.GetInt("timebox.color.red")),
			G: byte(viper.GetInt("timebox.color.green")),
			B: byte(viper.GetInt("timebox.color.blue")),
		})

		if err := tbConn.SetBrightness(100); err != nil {
			log.Printf("unable to set timebox brightness: %s\n", err.Error())
		}
		if err := tbConn.SetTime(time.Now()); err != nil {
			log.Printf("unable to set timebox time: %s\n", err.Error())
		}

		if wc != nil {
			go func() {
				pushWeather := func() {
					r := wc.LatestReading()
					if r == nil {
						return
					}

					var conds timebox.WeatherCondition
					switch r.Condition {
					case weatherv1.WeatherCondition_WEATHER_CONDITION_SUNNY,
						weatherv1.WeatherCondition_WEATHER_CONDITION_MOSTLY_SUNNY:
						conds = timebox.WeatherDarkClear
					case weatherv1.WeatherCondition_WEATHER_CONDITION_PARTLY_CLOUDY:
						conds = timebox.WeatherDarkPartiallyCoudy
					case weatherv1.WeatherCondition_WEATHER_CONDITION_MOSTLY_CLOUDY,
						weatherv1.WeatherCondition_WEATHER_CONDITION_OVERCAST:
						conds = timebox.WeatherDarkCloudy
					case weatherv1.WeatherCondition_WEATHER_CONDITION_LIGHT_RAIN,
						weatherv1.WeatherCondition_WEATHER_CONDITION_RAIN:
						conds = timebox.WeatherDarkRain
					case weatherv1.WeatherCondition_WEATHER_CONDITION_HEAVY_RAIN:
						conds = timebox.WeatherDarkRainAndLightning
					case weatherv1.WeatherCondition_WEATHER_CONDITION_FREEZING_RAIN,
						weatherv1.WeatherCondition_WEATHER_CONDITION_SNOW:
						conds = timebox.WeatherDarkSnow
					case weatherv1.WeatherCondition_WEATHER_CONDITION_NIGHT:
						conds = timebox.WeatherDarkClear
					default:
						conds = timebox.WeatherSun
					}

					log.Printf("weather shows feels-like %0.2f C (actual %0.2f C) with condition %s\n", r.FeelsLikeC, r.TempC, r.Condition)
					if err := tbConn.SetTemperatureAndWeather(int(r.FeelsLikeC), timebox.Celsius, conds); err != nil {
						log.Printf("unable to send weather to timebox: %s\n", err.Error())
					}
				}

				pushWeather()
				for {
					select {
					case <-ctx.Done():
						return
					case <-time.After(10 * time.Minute):
					}
					pushWeather()
				}
			}()
		}

		tbc = tbConn
	}

	// Set up the Bluetooth config
	// THe adapter ID is the interface name on the system, i.e. hci0
	var btAdapter *adapter.Adapter1
	btAdapterID := viper.GetString("bluetooth.adapter-id")
	if len(btAdapterID) > 0 {
		btAdapter, err = adapter.NewAdapter1FromAdapterID(btAdapterID)
		if err != nil {
			log.Fatalf("unable to get bt adapter from ID %s: %s\n", btAdapterID, err.Error())
		}
	}

	// Retrieve any static media playlists
	var playlists []ui.MediaPlaylist
	if err := viper.UnmarshalKey("media-playlists", &playlists); err != nil {
		log.Printf("unable to retrieve playlists: %s\n", err.Error())
	}

	// Set up the UI
	hc := controllers.NewHome(tbc)
	hs := screens.NewHome(hc)

	var mps *screens.MediaPlayer
	var linuxMpc *controllers.LinuxMediaPlayer
	var spotifyMpc *controllers.SpotifyMediaPlayer
	var soloistMpc *controllers.SoloistMediaPlayer
	var apiMPC MediaPlayerController
	var bridgeMPC controllers.BridgeMediaPlayerController
	var playlistPlaybackController controllers.PlaylistPlaybackController

	switch playback.Control {
	case playbackControlLocal:
		var opts []controllers.LinuxMediaPlayerOption
		if playback.MPRISPrefix != "" {
			opts = append(opts, controllers.WithMPRISNamePrefix(playback.MPRISPrefix))
		}
		if playback.ConnectDevice != "" {
			opts = append(opts, controllers.WithSpotifyConnect(controllers.NewSpotifyConnect(spotifyClient), playback.ConnectDevice))
		}
		log.Printf("*** Playback: local control (MPRIS + PulseAudio), Spotify Connect device %q, MPRIS prefix %q\n", playback.ConnectDevice, playback.MPRISPrefix)

		linuxMpc = controllers.NewLinuxMediaPlayer(mprisConn, pulseAudioClient, opts...)
		mps = screens.NewMediaPlayer(hs, linuxMpc)
		apiMPC = linuxMpc
		bridgeMPC = linuxMpc
		playlistPlaybackController = linuxMpc

	case playbackControlSoloist:
		soloistClient, err := controllers.NewSoloistClient(ctx, soloist.WSAddr)
		if err != nil {
			log.Fatalf("unable to connect to soloist websocket api at %s: %s\n", soloist.WSAddr, err.Error())
		}
		defer soloistClient.Close()

		log.Printf("*** Playback: Soloist control (WebSocket API at %s), Spotify Connect device %q\n", soloist.WSAddr, playback.ConnectDevice)
		soloistMpc = controllers.NewSoloistMediaPlayer(soloistClient, controllers.NewSpotifyConnect(spotifyClient), playback.ConnectDevice)
		mps = screens.NewMediaPlayer(hs, soloistMpc)
		apiMPC = soloistMpc
		bridgeMPC = soloistMpc
		playlistPlaybackController = soloistMpc

	default: // playbackControlSpotify
		log.Printf("*** Playback: Spotify control\n")
		spotifyMpc = controllers.NewSpotifyMediaPlayer(ctx, spotifyClient)
		mps = screens.NewMediaPlayer(hs, spotifyMpc)
		apiMPC = spotifyMpc
		bridgeMPC = spotifyMpc
		playlistPlaybackController = spotifyMpc
	}

	mpsc := controllers.NewMediaPlayerSetting(spotifyClient, pulseAudioClient)
	if err := mpsc.RefreshAudioOutputs(ctx); err != nil {
		log.Printf("unable to refresh audio outputs: %s\n", err.Error())
	}

	mpss := screens.NewMediaPlayerSetting(hs, mpsc)
	mpss.SetPlayerScreen(mps)
	mps.SetSettingsScreen(mpss)

	mplc := controllers.NewMediaPlaylist(spotifyClient, playlistPlaybackController, playlists)
	if err := mplc.RefreshPlaylists(ctx); err != nil {
		log.Printf("unable to refresh spotify playlists: %s\n", err.Error())
	}

	mpls := screens.NewMediaPlaylist(hs, mplc)
	mpls.SetPlayerScreen(mps)
	mps.SetPlaylistScreen(mpls)

	// Keep the playlists fresh
	go func() {
		for {
			time.Sleep(time.Hour)

			if err := mplc.RefreshPlaylists(context.Background()); err != nil {
				log.Printf("unable to refresh spotify playlist: %s\n", err.Error())
			} else {
				log.Printf("playlists refreshed\n")
			}
		}
	}()

	if tbc != nil {
		sc := controllers.NewScoreboard(tbc)
		_ = screens.NewScoreboard(hs, sc)
	}

	if wc != nil {
		_ = screens.NewWeather(hs, wc)
	}

	bs := controllers.NewBluetoothSetting(btAdapter, btAdapterID)
	if err := bs.RefreshDevices(ctx); err != nil {
		log.Printf("unable to refresh bluetooth devices: %s\n", err.Error())
	}
	_ = screens.NewBluetoothSetting(hs, bs)

	// Set up house device control, if configured. Each configured room gets
	// its own device-list/device-control screen pair and its own connection,
	// kept open only while one of those two screens is active (see
	// controllers.House.Start/Stop).
	if viper.IsSet("house.addr") {
		var houseRooms []houseRoomConfig
		if err := viper.UnmarshalKey("house.rooms", &houseRooms); err != nil {
			log.Printf("unable to retrieve house rooms: %s\n", err.Error())
		}

		for _, room := range houseRooms {
			if room.RoomID == "" {
				continue
			}

			hc, err := controllers.NewHouse(
				ctx,
				viper.GetString("house.addr"),
				viper.GetBool("house.use-tls"),
				viper.GetString("house.ca-cert"),
				viper.GetString("house.cert-file"),
				viper.GetString("house.key-file"),
				viper.GetString("house.server-name"),
				room.RoomID,
			)
			if err != nil {
				log.Printf("unable to set up house room %s: %s\n", room.RoomID, err.Error())
				continue
			}

			label := room.Label
			if label == "" {
				label = room.RoomID
			}

			hdl := screens.NewHouseDeviceList(hs, label, hc)
			hdc := screens.NewHouseDeviceControl(hdl, hc)
			hdl.SetControlScreen(hdc)
		}
	} else {
		log.Printf("no house address provided, will not display house device screens\n")
	}

	d := deskpad.NewDeck(hs)
	var streamDeckSurface *deskpad.StreamDeckSurface
	if sd != nil {
		streamDeckSurface = deskpad.NewStreamDeckSurface(sd)
		d.RegisterSurface(streamDeckSurface)
	}

	webSurface := deskpad.NewWebSurface()
	d.RegisterSurface(webSurface)
	d.RefreshScreen()

	if streamDeckSurface != nil {
		go streamDeckSurface.Run(ctx, d)
	}

	// Expose this DeskPad instance itself as a house bridge: its media
	// playback, volume, and screen selection become one house MediaPlayer
	// device that a house aggregator can dial into. This is the server side
	// of the house protocol - the House controller(s) set up above are the
	// client side, talking to other bridges. The two are deliberately
	// separate roles for now; fully decoupling DeskPad's own model from
	// "house client" vs "house server" is a larger, unrelated effort.
	if addr := viper.GetString("bridge.addr"); addr != "" {
		deviceID := viper.GetString("bridge.device-id")
		if deviceID == "" {
			if hostname, err := os.Hostname(); err == nil {
				deviceID = hostname
			} else {
				deviceID = "deskpad"
			}
		}
		deviceName := viper.GetString("bridge.device-name")
		if deviceName == "" {
			deviceName = deviceID
		}

		apps := append([]deskpad.Screen{hs}, hs.Screens()...)
		br := controllers.NewBridge(deviceID, deviceName, d, apps, bridgeMPC)

		srvOpts, err := bridgeServerOptions()
		if err != nil {
			log.Fatalf("unable to configure bridge server: %s\n", err.Error())
		}

		lis, err := net.Listen("tcp", addr)
		if err != nil {
			log.Fatalf("unable to listen for bridge service on %s: %s\n", addr, err.Error())
		}

		grpcServer := grpc.NewServer(srvOpts...)
		houseapi.RegisterBridgeServiceServer(grpcServer, br)

		log.Printf("starting house bridge service on %s as device %q\n", addr, deviceID)
		go func() {
			if err := grpcServer.Serve(lis); err != nil {
				log.Printf("house bridge service stopped: %s\n", err.Error())
			}
		}()
		go func() {
			<-ctx.Done()
			grpcServer.GracefulStop()
		}()
	} else {
		log.Printf("no bridge address provided, will not expose this DeskPad instance as a house bridge\n")
	}

	// Set up the API
	go func() {
		api := &API{
			mpc:                apiMPC,
			mplc:               mplc,
			mpsc:               mpsc,
			d:                  d,
			web:                webSurface,
			authToken:          viper.GetString("web.auth-token"),
			soloistKeyIssuedOn: soloist.KeyIssuedOn,
		}

		mux := http.NewServeMux()
		mux.HandleFunc("/", api.Index)
		mux.HandleFunc("/manifest.webmanifest", api.WebAsset)
		mux.HandleFunc("/service-worker.js", api.WebAsset)
		mux.HandleFunc("/icons/", api.WebAsset)
		mux.HandleFunc("/status", api.Status)
		mux.HandleFunc("/api/ui/state", api.UIState)
		mux.HandleFunc("/api/ui/events", api.UIEvents)
		mux.HandleFunc("/api/ui/keys/", api.UIPressKey)

		addr := viper.GetString("web.addr")
		log.Printf("starting http api on %s\n", addr)
		if err := http.ListenAndServe(addr, mux); err != nil && err != http.ErrServerClosed {
			log.Printf("http api stopped: %s\n", err.Error())
		}
	}()

	<-ctx.Done()
	d.Clear()
}
