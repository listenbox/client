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

// appleCommands manage a podcast's Podcasts Connect API key, with which
// Listenbox hands Apple Podcasts the podcast's HLS video.
func (app *application) appleCommands() *cobra.Command {
	apple := &cobra.Command{Use: "apple", Short: "Deliver a video podcast to Apple Podcasts"}
	key := &cobra.Command{Use: "key", Short: "Manage a podcast's Podcasts Connect API key"}
	set := &cobra.Command{
		Use:   "set",
		Short: "Save a Podcasts Connect API key from your own account and deliver the podcast's video",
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
		Use: "status", Short: "Show the key and how far the podcast's video has reached Apple", Args: cobra.NoArgs,
		RunE: app.appleStatus,
	}
	status.Flags().Bool(jsonFlag, false, "Print the full response as JSON")
	key.AddCommand(set, remove)
	for _, command := range []*cobra.Command{set, remove, status} {
		command.Flags().String(showFlag, "", "Podcast slug")
		_ = command.MarkFlagRequired(showFlag)
	}
	apple.AddCommand(key, status)
	return apple
}

func applePath(c *cobra.Command) string {
	return "/s/shows/" + url.PathEscape(strings.TrimSpace(flagString(c, showFlag))) + "/apple-podcasts"
}

func (app *application) setAppleKey(c *cobra.Command, _ []string) error {
	privateKey, err := readAppleKeyFile(flagString(c, "key-file"))
	if err != nil {
		return err
	}
	var status p.ApplePodcasts
	if err := app.api.JSON(c.Context(), "PUT", applePath(c)+"/key", p.SaveApplePodcastsKey{
		IssuerId: strings.TrimSpace(flagString(c, "issuer")), KeyId: strings.TrimSpace(flagString(c, "key-id")),
		PrivateKey: privateKey,
	}, &status); err != nil {
		return err
	}
	fmt.Println("Apple accepted the key. Listenbox now delivers this podcast's video to Apple Podcasts.")
	printAppleStatus(status)
	return nil
}

func readAppleKeyFile(path string) (string, error) {
	file, err := os.Open(path)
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
		return errors.New("pass --yes to forget the podcast's Podcasts Connect key")
	}
	if err := app.api.JSON(c.Context(), "DELETE", applePath(c)+"/key", nil, nil); err != nil {
		return err
	}
	fmt.Println("Forgot the Podcasts Connect key. Videos Apple already has stay there.")
	return nil
}

func (app *application) appleStatus(c *cobra.Command, _ []string) error {
	var status p.ApplePodcasts
	if err := app.api.JSON(c.Context(), "GET", applePath(c), nil, &status); err != nil {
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
	fmt.Printf("Key %s, issuer %s, accepted %s\n", status.Key.KeyId, status.Key.IssuerId,
		time.UnixMilli(status.Key.VerifiedAt).UTC().Format(time.RFC3339))
	fmt.Printf("%d delivered\t%d waiting\n", status.Delivered, status.Waiting)
	if status.Problem != nil {
		fmt.Println(*status.Problem)
	}
}
