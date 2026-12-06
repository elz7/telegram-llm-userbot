package main

import (
	"context"
	"slices"
	"strings"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
)

func populatePeersAll() bool {
	return slices.Contains(populatePeers, "all")
}

func populatePeersFlagHandler(v string) error {
	if v == "" {
		populatePeers = []string{"all"}
		return nil
	}

	for x := range strings.SplitSeq(v, ",") {
		x = strings.TrimSpace(x)
		if x != "" {
			populatePeers = append(populatePeers, x)
		}
	}

	return nil
}

func updateAccountPrivacy(ctx context.Context, client *telegram.Client) error {
	logger.Info("Updating privacy settings")

	api := client.API()
	disallowAll := []tg.InputPrivacyRuleClass{&tg.InputPrivacyValueDisallowAll{}}

	api.AccountSetPrivacy(ctx, &tg.AccountSetPrivacyRequest{
		Key:   &tg.InputPrivacyKeyPhoneNumber{},
		Rules: disallowAll,
	})

	api.AccountSetPrivacy(ctx, &tg.AccountSetPrivacyRequest{
		Key:   &tg.InputPrivacyKeyForwards{},
		Rules: disallowAll,
	})

	api.AccountSetPrivacy(ctx, &tg.AccountSetPrivacyRequest{
		Key:   &tg.InputPrivacyKeyPhoneCall{},
		Rules: disallowAll,
	})

	api.AccountSetPrivacy(ctx, &tg.AccountSetPrivacyRequest{
		Key:   &tg.InputPrivacyKeyPhoneP2P{},
		Rules: disallowAll,
	})

	return nil
}
