// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"phon/internal/push"
)

// initCLI prints the secrets a new self-hosted server needs (`phon init`),
// for a .env file next to compose.yaml. Nothing is written or sent anywhere.
func initCLI() error {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	tok := make([]byte, 18)
	if _, err := rand.Read(tok); err != nil {
		return err
	}
	salt := make([]byte, 24)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	vapid, err := push.GenerateKeys()
	if err != nil {
		return err
	}
	fmt.Printf(`# Phon server secrets, made by "phon init". Keep this file private (chmod 600)
# and back up PHON_MASTER_KEY with your data: without it the stored keys and
# feed passwords in the database cannot be read.
PHON_ORIGIN=https://phon.example.org
PHON_MASTER_KEY=%s
# The first person to sign up enters this code and becomes the admin. Remove
# it once you have signed up.
PHON_SETUP_TOKEN=%s
# Web push notifications.
PHON_VAPID_PUBLIC=%s
PHON_VAPID_PRIVATE=%s
# Optional: Desert Ant Voz and Who (transcripts and speaker labels, voz service).
# DAL_API_KEY is the key of the server application you register at
# platform.desertant.com; DAL_DEVICE_ID_SECRET salts the device ids sent to
# Desert Ant (any long random string, never changed: changing it makes every
# device count again).
DAL_API_KEY=
DAL_DEVICE_ID_SECRET=%s
# Domain moves only (docs/SELF-HOSTING.md): the name passkeys were made on,
# and the server's other addresses.
# PHON_RP_ID=
# PHON_RELATED_ORIGINS=
# Optional: Podcast Index (search and recommendations), free at api.podcastindex.org.
PODCASTINDEX_KEY=
PODCASTINDEX_SECRET=
`, base64.StdEncoding.EncodeToString(key), base64.RawURLEncoding.EncodeToString(tok), vapid.Public, vapid.Private,
		base64.RawURLEncoding.EncodeToString(salt))
	return nil
}
