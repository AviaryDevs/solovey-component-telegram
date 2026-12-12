//go:build !minimal

package telegram

type proxyConfig struct{ url, username, password string }

func telegramProxyConfig(settings TransportSettings) (proxyConfig, error) {
	proxyURL, err := settings.GetTelegramProxyURL()
	if err != nil {
		return proxyConfig{}, err
	}
	username, err := settings.GetTelegramProxyUsername()
	if err != nil {
		return proxyConfig{}, err
	}
	password, err := settings.GetTelegramProxyPassword()
	if err != nil {
		return proxyConfig{}, err
	}
	return proxyConfig{
		url:      proxyURL,
		username: username,
		password: password,
	}, nil
}
