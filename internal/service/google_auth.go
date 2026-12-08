package service

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/api/idtoken"
)

// GoogleIdentity represents verified identity claims extracted from a Google ID Token.
type GoogleIdentity struct {
	Email         string
	EmailVerified bool
}

// GoogleTokenVerifier validates a raw Google ID token and returns the verified identity.
type GoogleTokenVerifier interface {
	Verify(ctx context.Context, credential string) (*GoogleIdentity, error)
}

// GoogleTokenVerifierFunc adapts a plain function to GoogleTokenVerifier for testing.
type GoogleTokenVerifierFunc func(ctx context.Context, credential string) (*GoogleIdentity, error)

// Verify implements GoogleTokenVerifier.
func (f GoogleTokenVerifierFunc) Verify(ctx context.Context, credential string) (*GoogleIdentity, error) {
	return f(ctx, credential)
}

// GoogleIDTokenVerifier validates Google ID Tokens using google.golang.org/api/idtoken.
type GoogleIDTokenVerifier struct {
	clientID   string
	validateFn func(ctx context.Context, idToken, audience string) (*idtoken.Payload, error)
}

// NewGoogleIDTokenVerifier constructs a verifier bound to the configured OAuth Client ID.
func NewGoogleIDTokenVerifier(clientID string) *GoogleIDTokenVerifier {
	return &GoogleIDTokenVerifier{
		clientID:   strings.TrimSpace(clientID),
		validateFn: idtoken.Validate,
	}
}

// Verify validates signature, audience, and expiration of credential and extracts email claims.
func (v *GoogleIDTokenVerifier) Verify(ctx context.Context, credential string) (*GoogleIdentity, error) {
	if v == nil || v.clientID == "" {
		return nil, errors.New("google client id is not configured")
	}
	raw := strings.TrimSpace(credential)
	if raw == "" {
		return nil, errors.New("empty google credential")
	}

	validate := v.validateFn
	if validate == nil {
		validate = idtoken.Validate
	}

	payload, err := validate(ctx, raw, v.clientID)
	if err != nil {
		return nil, err
	}
	if payload == nil || payload.Claims == nil {
		return nil, errors.New("missing token claims")
	}

	emailRaw, _ := payload.Claims["email"].(string)
	email := strings.ToLower(strings.TrimSpace(emailRaw))
	emailVerified, _ := payload.Claims["email_verified"].(bool)

	if email == "" {
		return nil, errors.New("missing email claim")
	}

	return &GoogleIdentity{
		Email:         email,
		EmailVerified: emailVerified,
	}, nil
}
