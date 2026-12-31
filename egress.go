package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	sdk "github.com/urnetwork/sdk/v2026"

)

// egress owns the URnetwork Device and keeps it pinned to a single screened
// US provider (ConnectLocationId.ClientId). Providers rotate and go
// offline, so screening repeats: on startup, periodically, and after
// repeated dial failures. Until a clean provider is pinned, DialContext
// waits (bounded by the caller's context) instead of leaking traffic out
// of an unscreened exit.
type egress struct {
	manager   *sdk.NetworkSpaceManager
	api       *sdk.Api
	device    *sdk.DeviceLocal
	clientJWT string

	exitInfoURL string
	opts        ScreenOptions

	mu              sync.Mutex
	ready           bool
	detail          string
	currentProvider *sdk.Id
	consecutiveFail int

	screenMu sync.Mutex // one screening pass at a time
}

func (e *egress) Close() {
	e.device.Close()
	e.manager.Close()
}

func (e *egress) Status() (bool, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ready, e.detail
}

func (e *egress) setStatus(ready bool, detail string) {
	e.mu.Lock()
	e.ready, e.detail = ready, detail
	e.mu.Unlock()
	log.Printf("egress: ready=%v %s", ready, detail)
}

func (e *egress) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, fmt.Errorf("egress: network %q not supported (TCP only)", network)
	}
	// Wait for a screened provider, but do not hang forever: the caller
	// (VLESS handler) bounds this with a 30s context.
	for {
		ready, _ := e.Status()
		if ready {
			break
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("egress: no screened provider yet: %w", ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
	conn, err := e.device.DialContext(ctx, network, addr)
	e.mu.Lock()
	if err != nil {
		e.consecutiveFail++
		if e.consecutiveFail >= 3 {
			e.consecutiveFail = 0
			e.ready = false
			e.detail = "dial failures; re-screening"
			go e.screenOnce(context.Background(), e.currentProvider)
		}
	} else {
		e.consecutiveFail = 0
	}
	e.mu.Unlock()
	return conn, err
}

// screenLoop screens once at startup, then re-verifies the current exit
// every 30 minutes and re-screens if it stops being clean.
func (e *egress) screenLoop() {
	e.screenOnce(context.Background(), nil)
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		info, err := e.fetchExitInfo(context.Background())
		if err == nil {
			tried++
		if info.IsResidential {
			residentialHits++
		}
		if ok, why := info.Clean(e.opts); ok {
				e.setStatus(true, "provider pinned, exit clean")
				continue
			} else {
				log.Printf("egress: current exit no longer clean (%s); re-screening", why)
			}
		} else {
			log.Printf("egress: exit re-check failed (%v); re-screening", err)
		}
		e.mu.Lock()
		current := e.currentProvider
		e.mu.Unlock()
		e.screenOnce(context.Background(), current)
	}
}

// screenOnce tries US providers one at a time: pin, settle, fetch the exit
// info THROUGH the device, and keep the first clean one.
func (e *egress) screenOnce(ctx context.Context, exclude *sdk.Id) {
	if !e.screenMu.TryLock() {
		return
	}
	defer e.screenMu.Unlock()

	locationID, err := e.usLocationID(ctx)
	if err != nil {
		e.setStatus(false, "find US location: "+err.Error())
		return
	}

	specs := sdk.NewProviderSpecList()
	specs.Add(&sdk.ProviderSpec{LocationId: locationID})
	args := &sdk.FindProviders2Args{
		Specs: specs,
		Count: 100,
		// NOTE: ExitClass:"residential" exists in the SDK but is Pro-only
		// (refused for free networks), so it is deliberately NOT set;
		// residential-ness is verified ourselves via the exit check.
	}
	if exclude != nil {
		ex := sdk.NewIdList()
		ex.Add(exclude)
		args.ExcludeClientIds = ex
	}
	findCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	result, err := e.api.FindProviders2SyncWithContext(findCtx, args)
	cancel()
	if err != nil {
		e.setStatus(false, "find providers: "+err.Error())
		return
	}
	if result == nil {
		e.setStatus(false, "find providers: empty result")
		return
	}
	if result.ProviderStats == nil || result.ProviderStats.Len() == 0 {
		e.setStatus(false, "no US providers returned")
		return
	}

	order := rand.Perm(result.ProviderStats.Len())
	tried, residentialHits := 0, 0
	defer func() {
		log.Printf("egress: pass summary tried=%d residential_hits=%d", tried, residentialHits)
	}()
	for _, i := range order {
		provider := result.ProviderStats.Get(i)
		if provider == nil || provider.ClientId == nil {
			continue
		}
		// Pin the whole device to this single provider.
		e.device.SetConnectLocation(&sdk.ConnectLocation{
			ConnectLocationId: &sdk.ConnectLocationId{ClientId: provider.ClientId},
		})
		var info ExitInfo
		var fetchErr error
		for attempt := 0; attempt < 3; attempt++ {
			time.Sleep(5 * time.Second) // let the window settle on the new provider
			info, fetchErr = e.fetchExitInfo(ctx)
			if fetchErr == nil {
				break
			}
		}
		if fetchErr != nil {
			log.Printf("egress: provider %s exit check failed: %v", provider.ClientId.String(), fetchErr)
			continue
		}
		tried++
		if info.IsResidential {
			residentialHits++
		}
		if ok, why := info.Clean(e.opts); ok {
			e.mu.Lock()
			e.currentProvider = provider.ClientId
			e.mu.Unlock()
			e.setStatus(true, fmt.Sprintf("provider %s pinned, exit %s clean", provider.ClientId.String(), info.IP))
			return
		} else {
			log.Printf("egress: provider %s exit %s rejected: %s", provider.ClientId.String(), info.IP, why)
		}
	}
	e.setStatus(false, "no clean US provider in this pass; will retry")
	// Retry later rather than giving up (providers rotate).
	time.AfterFunc(2*time.Minute, func() { e.screenOnce(context.Background(), exclude) })
}

// fetchExitInfo GETs the IP-quality endpoint through the URnetwork device,
// so the answer describes the provider exit IP.
func (e *egress) fetchExitInfo(ctx context.Context) (ExitInfo, error) {
	transport := &http.Transport{DialContext: e.device.DialContext}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	reqCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, e.exitInfoURL, nil)
	if err != nil {
		return ExitInfo{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return ExitInfo{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ExitInfo{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return ExitInfo{}, fmt.Errorf("exit info HTTP %d", resp.StatusCode)
	}
	return ParseExitInfo(body)
}

// usLocationID resolves the United States country location id, via
// UR_LOCATION_ID if set, else the find-provider-locations API route
// (the old find-locations route was removed server-side).
func (e *egress) usLocationID(ctx context.Context) (*sdk.Id, error) {
	if v := os.Getenv("UR_LOCATION_ID"); v != "" {
		return sdk.ParseId(v)
	}
	payload, _ := json.Marshal(map[string]any{"query": "United States"})
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost,
		"https://api.bringyour.com/network/find-provider-locations", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.clientJWT)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("find-provider-locations HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Locations []struct {
			LocationId   string `json:"location_id"`
			LocationType string `json:"location_type"`
			CountryCode  string `json:"country_code"`
			Name         string `json:"name"`
		} `json:"locations"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	for _, loc := range parsed.Locations {
		isCountry := strings.EqualFold(loc.LocationType, sdk.LocationTypeCountry) || strings.EqualFold(loc.LocationType, "country")
		isUS := strings.EqualFold(loc.CountryCode, "us") || strings.EqualFold(loc.Name, "United States") || strings.EqualFold(loc.Name, "USA")
		if isCountry && isUS {
			return sdk.ParseId(loc.LocationId)
		}
	}
	// Fallback: any location explicitly named United States.
	for _, loc := range parsed.Locations {
		if strings.EqualFold(loc.Name, "United States") {
			return sdk.ParseId(loc.LocationId)
		}
	}
	return nil, fmt.Errorf("US country location not found in %d locations", len(parsed.Locations))
}
