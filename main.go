// Command relay-ur is the deployable backup-line relay:
//
//	Clash Mi (iPad) --VLESS/WS/TLS--> Render (this process)
//	    --URnetwork Device (pinned to one screened US provider)--> internet
//
// It is the user's OWN line end to end: her own URnetwork account/API key,
// her own Render service, her own VLESS UUID. Nothing is shared with anyone
// else and traffic is accounted separately.
//
// Secrets come only from environment variables (Render dashboard):
// URNETWORK_API_KEY (or URNETWORK_CLIENT_JWT) and VLESS_UUID. Never put
// them in the repo, in chat, or in logs.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	sdk "github.com/urnetwork/sdk/v2026"

)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)

	uuid, err := ParseUUID(os.Getenv("VLESS_UUID"))
	if err != nil {
		log.Fatalf("VLESS_UUID: %v (set your own UUID in the Render dashboard; the Clash Mi config must use the exact same value)", err)
	}
	wsPath := envOr("WS_PATH", "/ws")
	port := envOr("PORT", "8080") // Render injects PORT; must bind 0.0.0.0:$PORT.

	ctx := context.Background()
	egress, err := startEgress(ctx)
	if err != nil {
		log.Fatalf("egress start: %v", err)
	}
	defer egress.Close()

	srv := &Server{
		UUID:   uuid,
		Path:   wsPath,
		Dialer: egress,
		Status: egress.Status,
	}
	addr := "0.0.0.0:" + port
	log.Printf("relay-ur listening on %s%s (TLS terminated by Render edge)", addr, wsPath)
	server := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 30 * time.Second,
	}
	log.Fatal(server.ListenAndServe())
}

// startEgress provisions (or reuses) an ordinary URnetwork device client —
// NOT a hosted proxy — and starts provider screening in the background so
// the HTTP listener comes up immediately for Render health checks.
func startEgress(ctx context.Context) (*egress, error) {
	manager := sdk.NewNetworkSpaceManagerNoStorage()
	space := manager.UpdateNetworkSpaceValues(
		sdk.NewNetworkSpaceKey("ur.network", "main"),
		&sdk.NetworkSpaceValues{MigrationHostName: "bringyour.com"},
	)
	api := space.GetApi()

	clientJWT := os.Getenv("URNETWORK_CLIENT_JWT")
	if clientJWT == "" {
		apiKey := os.Getenv("URNETWORK_API_KEY")
		if apiKey == "" {
			manager.Close()
			return nil, errString("set URNETWORK_API_KEY (from your own URnetwork account) or URNETWORK_CLIENT_JWT in the Render dashboard")
		}
		// The API key (urn_...) is a root/network credential, not a device
		// credential: exchange it for a scoped client JWT via
		// POST /network/auth-client WITHOUT a proxy_config. With a
		// proxy_config this would create a hosted proxy, which the free
		// plan refuses (pro_required) — that path is deliberately not used.
		api.SetByJwt(apiKey)
		args := &sdk.AuthNetworkClientArgs{
			DeviceDescription: "relay-ur backup line",
			DeviceSpec:        "go",
		}
		if cid := os.Getenv("URNETWORK_CLIENT_ID"); cid != "" {
			id, err := sdk.ParseId(cid)
			if err != nil {
				manager.Close()
				return nil, err
			}
			args.ClientId = id
		}
		provisionCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		result, err := api.AuthNetworkClientSyncWithContext(provisionCtx, args)
		cancel()
		if err != nil {
			manager.Close()
			return nil, err
		}
		if result.Error != nil {
			manager.Close()
			// Includes UpgradeRequired (Pro): stop here. Do not pay,
			// do not bind a card; report back instead.
			return nil, errString("auth-client refused: " + result.Error.Message)
		}
		clientJWT = result.ByClientJwt
		if result.ClientId != nil {
			log.Printf("provisioned URnetwork client %s (set URNETWORK_CLIENT_ID to this in Render to reuse it across restarts)", result.ClientId.String())
		}
	}

	api.SetByJwt(clientJWT)

	var instanceID *sdk.Id
	if v := os.Getenv("URNETWORK_INSTANCE_ID"); v != "" {
		id, err := sdk.ParseId(v)
		if err != nil {
			manager.Close()
			return nil, err
		}
		instanceID = id
	} else {
		instanceID = sdk.NewId()
		log.Printf("URNETWORK_INSTANCE_ID not set; using ephemeral %s (set a stable UUID in Render so restarts keep one identity)", instanceID.String())
	}

	device, err := sdk.NewDeviceLocalWithDefaults(space, clientJWT, "relay-ur backup line", "go", "1", instanceID, false)
	if err != nil {
		manager.Close()
		return nil, err
	}

	maxFraud := 20.0
	if v := os.Getenv("MAX_FRAUD_SCORE"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			maxFraud = f
		}
	}
	opts := DefaultScreenOptions()
	opts.MaxFraudScore = maxFraud
	// IPPure's info endpoint may not return a blacklist field at all;
	// unknown blacklist alone must not reject an otherwise clean
	// residential exit. Residential and fraud score stay strict.
	opts.AllowUnknownBlacklist = true
	if os.Getenv("SCREEN_ALLOW_UNKNOWN") == "1" {
		opts.AllowUnknownFraud = true
		opts.AllowUnknownResid = true
		opts.AllowUnknownBlacklist = true
	}

	e := &egress{
		manager:     manager,
		api:         api,
		device:      device,
		clientJWT:   clientJWT,
		exitInfoURL: envOr("EXIT_INFO_URL", "https://my.ippure.com/v1/info"),
		opts:        opts,
		detail:      "screening providers",
	}
	go e.screenLoop()
	return e, nil
}

type errString string

func (e errString) Error() string { return string(e) }
