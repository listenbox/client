package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"github.com/spf13/cobra"
)

const appleKeyFileLimit = 8192

// appleCommands manage the team's Podcasts Connect API key, with which
// Listenbox hands Apple Podcasts each video podcast's HLS video.
func (app *application) appleCommands() *cobra.Command {
	apple := &cobra.Command{Use: "apple", Short: "Deliver video podcasts to Apple Podcasts"}
	key := &cobra.Command{Use: "key", Short: "Manage the team's Podcasts Connect API key"}
	set := &cobra.Command{
		Use:   "set",
		Short: "Save a Podcasts Connect API key from your own account and deliver every video podcast's video",
		Args:  cobra.NoArgs,
		RunE:  app.setAppleKey,
	}
	set.Flags().String("issuer", "", "Issuer ID shown above the keys in Podcasts Connect")
	set.Flags().String("key-id", "", "Key ID of the key")
	set.Flags().String("key-file", "", "The .p8 file Podcasts Connect downloaded")
	for _, name := range []string{"issuer", "key-id", "key-file"} {
		_ = set.MarkFlagRequired(name)
	}
	remove := &cobra.Command{
		Use: removeCommand, Short: "Forget the key; videos Apple already has stay there", Args: cobra.NoArgs,
		RunE: app.removeAppleKey,
	}
	remove.Flags().Bool("yes", false, "Confirm removal")
	status := &cobra.Command{
		Use: "status", Short: "Show the key and how far each video podcast has reached Apple", Args: cobra.NoArgs,
		RunE: app.appleStatus,
	}
	status.Flags().Bool(jsonFlag, false, "Print the full response as JSON")
	key.AddCommand(set, remove)
	for _, command := range []*cobra.Command{set, remove, status} {
		command.Flags().String(teamFlag, "", "Team ID or name; defaults to the authorized team")
	}
	apple.AddCommand(key, status)
	return apple
}

func (app *application) appleQuery(c *cobra.Command) (string, error) {
	team := strings.TrimSpace(flagString(c, teamFlag))
	if team == "" {
		return "", nil
	}
	id, err := app.findTeam(c.Context(), team, false)
	if err != nil {
		return "", err
	}
	return "?team_id=" + url.QueryEscape(id), nil
}

func (app *application) setAppleKey(c *cobra.Command, _ []string) error {
	query, err := app.appleQuery(c)
	if err != nil {
		return err
	}
	privateKey, err := readAppleKeyFile(flagString(c, "key-file"))
	if err != nil {
		return err
	}
	var status p.ApplePodcasts
	if err := app.api.JSON(c.Context(), "PUT", "/s/team/apple-podcasts/key"+query, p.SaveApplePodcastsKey{
		IssuerId: strings.TrimSpace(flagString(c, "issuer")), KeyId: strings.TrimSpace(flagString(c, "key-id")),
		PrivateKey: privateKey,
	}, &status); err != nil {
		return err
	}
	fmt.Println("Apple accepted the key. Listenbox now delivers each video podcast's video to Apple Podcasts.")
	printAppleStatus(status)
	return nil
}

func readAppleKeyFile(path string) (string, error) {
	file, err := os.Open(path) //nolint:gosec // The person names their own key file.
	if err != nil {
		return "", fmt.Errorf("read --key-file: %w", err)
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, appleKeyFileLimit+1))
	if err != nil {
		return "", fmt.Errorf("read --key-file: %w", err)
	}
	if len(raw) > appleKeyFileLimit {
		return "", errors.New("--key-file is larger than a Podcasts Connect key; pass the .p8 file Apple downloaded")
	}
	return string(raw), nil
}

func (app *application) removeAppleKey(c *cobra.Command, _ []string) error {
	if yes, _ := c.Flags().GetBool("yes"); !yes {
		return errors.New("pass --yes to forget the team's Podcasts Connect key")
	}
	query, err := app.appleQuery(c)
	if err != nil {
		return err
	}
	if err := app.api.JSON(c.Context(), "DELETE", "/s/team/apple-podcasts/key"+query, nil, nil); err != nil {
		return err
	}
	fmt.Println("Forgot the Podcasts Connect key. Videos Apple already has stay there.")
	return nil
}

func (app *application) appleStatus(c *cobra.Command, _ []string) error {
	query, err := app.appleQuery(c)
	if err != nil {
		return err
	}
	var status p.ApplePodcasts
	if err := app.api.JSON(c.Context(), "GET", "/s/team/apple-podcasts"+query, nil, &status); err != nil {
		return err
	}
	if asJSON, _ := c.Flags().GetBool(jsonFlag); asJSON {
		return printJSON(status)
	}
	printAppleStatus(status)
	return nil
}

func printAppleStatus(status p.ApplePodcasts) {
	if status.Key == nil {
		fmt.Println("No Podcasts Connect key. Run listenbox apple key set to add one from your own account.")
		return
	}
	fmt.Printf("Key %s, issuer %s, checked %s\n", status.Key.KeyId, status.Key.IssuerId,
		time.UnixMilli(status.Key.VerifiedAt).Local().Format(time.DateTime))
	if status.Key.Problem != nil {
		fmt.Println(*status.Key.Problem)
	}
	for _, show := range status.Shows {
		line := fmt.Sprintf("%s\t%d delivered\t%d waiting", show.Title, show.Delivered, show.Waiting)
		if show.Problem != nil {
			line += "\t" + *show.Problem
		}
		fmt.Println(line)
	}
}
