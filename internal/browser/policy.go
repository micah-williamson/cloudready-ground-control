package browser

import (
	"encoding/json/v2"
	"fmt"
)

// arguments are for every one of these browsers. None of them is what keeps the page in: the sandbox does that. They tell the browser where the gate
// is, and keep it from asking for websites by itself.
func arguments(profile string, proxy int) []string {
	return []string{
		"--user-data-dir=" + profile, "--no-startup-window", "--remote-debugging-pipe",
		// Also for localhost, which the browser would open directly otherwise
		fmt.Sprintf("--proxy-server=http://127.0.0.1:%d", proxy), "--proxy-bypass-list=<-loopback>",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp", "--disable-quic",
		"--no-first-run", "--no-default-browser-check", "--disable-default-apps", "--disable-extensions", "--disable-component-extensions-with-background-pages",
		"--disable-background-networking", "--disable-component-update", "--disable-domain-reliability", "--disable-sync", "--disable-breakpad",
		"--disable-client-side-phishing-detection", "--metrics-recording-only", "--no-pings",
		"--password-store=basic", "--use-mock-keychain", "--disk-cache-size=104857600",
	}
}

// policies are what an administrator can set, for what has no argument. Names that a browser doesn't know are ignored by it.
func policies() []byte {
	data, err := json.Marshal(map[string]any{
		"BrowserSignin": 0, "SyncDisabled": true, "PasswordManagerEnabled": false, "AutofillAddressEnabled": false, "AutofillCreditCardEnabled": false,
		"MetricsReportingEnabled": false, "SearchSuggestEnabled": false, "NetworkPredictionOptions": 2, "SafeBrowsingProtectionLevel": 0,
		"AlternateErrorPagesEnabled": false, "SpellCheckServiceEnabled": false, "TranslateEnabled": false, "DnsOverHttpsMode": "off",
		"DefaultBrowserSettingEnabled": false, "PromotionsEnabled": false, "BackgroundModeEnabled": false, "ComponentUpdatesEnabled": false,
		// What is typed in the address bar isn't sent to a search engine
		"DefaultSearchProviderEnabled": false,
		"NewTabPageLocation":           "about:blank", "HomepageLocation": "about:blank",
		// The page never gets what the person copied elsewhere without them pasting it, nor any device
		"DefaultClipboardSetting": 2, "DefaultGeolocationSetting": 2, "DefaultNotificationsSetting": 2, "DefaultWebUsbGuardSetting": 2, "DefaultSerialGuardSetting": 2,
		"DefaultWebHidGuardSetting": 2, "DefaultWebBluetoothGuardSetting": 2, "AudioCaptureAllowed": false, "VideoCaptureAllowed": false, "ScreenCaptureAllowed": false,
		"PrintingEnabled": false, "ExtensionInstallBlocklist": []string{"*"}, "URLBlocklist": []string{"*"},
		// Everything else is closed: files, and links that open another program, such as mailto, tel, ssh and those that nobody knows
		"URLAllowlist":      []string{"http://*", "https://*", "ws://*", "wss://*", "about:*", "data:*", "blob:*"},
		"BrowserThemeColor": "#2f6bff",
	})
	if err != nil {
		panic(err)
	}
	return data
}
