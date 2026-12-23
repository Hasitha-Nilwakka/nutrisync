package auth

import (
	"net"
	"os"
	"strconv"
	"strings"
)

type smtpDeliveryConfiguration struct {
	host         string
	address      string
	fromAddress  string
	username     string
	password     string
	requiresAuth bool
}

func resolveSMTPDeliveryConfiguration(configuredUser, configuredPassword, configuredHost, configuredAddress string) smtpDeliveryConfiguration {
	host := strings.TrimSpace(configuredHost)
	if host == "" {
		host = strings.TrimSpace(os.Getenv("SMTP_HOST"))
	}
	if host == "" {
		host = gmailSMTPHost
	}

	address := strings.TrimSpace(configuredAddress)
	if address == "" {
		port := strings.TrimSpace(os.Getenv("SMTP_PORT"))
		if port == "" {
			if host == gmailSMTPHost {
				port = "587"
			} else {
				port = "1025"
			}
		}
		address = net.JoinHostPort(host, port)
	}

	username := strings.TrimSpace(configuredUser)
	if username == "" {
		username = strings.TrimSpace(os.Getenv("SMTP_USERNAME"))
	}
	if username == "" {
		username = strings.TrimSpace(os.Getenv("EMAIL_USER"))
	}
	password := strings.TrimSpace(configuredPassword)
	if password == "" {
		password = strings.TrimSpace(os.Getenv("SMTP_PASSWORD"))
	}
	if password == "" {
		password = strings.TrimSpace(os.Getenv("EMAIL_APP_PASSWORD"))
	}
	fromAddress := strings.TrimSpace(os.Getenv("SMTP_FROM"))
	if fromAddress == "" {
		fromAddress = username
	}

	requiresAuth := host == gmailSMTPHost
	if configuredAuth := strings.TrimSpace(os.Getenv("SMTP_AUTH")); configuredAuth != "" {
		if parsedAuth, parseError := strconv.ParseBool(configuredAuth); parseError == nil {
			requiresAuth = parsedAuth
		}
	}

	return smtpDeliveryConfiguration{
		host: host, address: address, fromAddress: fromAddress,
		username: username, password: password, requiresAuth: requiresAuth,
	}
}
