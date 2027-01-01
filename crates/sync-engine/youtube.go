package syncengine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/gosimple/slug"
	"github.com/listenbox/client/crates/packager"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"github.com/listenbox/client/crates/youtubei"
	"golang.org/x/sync/errgroup"
)

const (
	playerResponseLimit   = 8 << 20
	maximumShowSlugLength = 63
	maximumPartWorkers    = 4
	secondsPerHour        = 3600
)

func osCreateProfile(directory string) error { return os.MkdirAll(directory, profileDirectoryMode) }
func IsYouTubeSource(source string) bool {
	u, err := url.Parse(source)
	return err == nil &&
		(u.Hostname() == youtubeDomainName || u.Hostname() == youtubeWebHost ||
			u.Hostname() == "m.youtube.com" || u.Hostname() == "youtu.be")
}

func CollectionSource(source string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(source))
	if err != nil || !validCollectionURL(u, source) {
		//nolint:staticcheck // Preserve existing end-user guidance.
		return "", errors.New(
			"Enter an HTTPS YouTube playlist or channel URL",
		)
	}
	if path, err := channelPath(u); err != nil {
		return "", err
	} else if path != "" {
		if u.Query().Has("list") || u.Query().Has("v") {
			return "", errors.New("channel URL cannot contain a playlist or video ID")
		}
		return "https://www.youtube.com" + path, nil
	}
	ids := u.Query()["list"]
	if u.Path != "/playlist" || len(ids) != 1 || len(ids[0]) < 2 || len(ids[0]) > 200 ||
		!validYouTubeID(ids[0]) {
		//nolint:staticcheck // Preserve existing end-user guidance.
		return "", errors.New(
			"Enter a public YouTube playlist or channel URL",
		)
	}
	return "https://www.youtube.com/playlist?list=" + ids[0], nil
}

// Tabs a channel URL may name. The home tab, /featured, stands for the channel
// itself.
const (
	videosTab = "/videos"
	shortsTab = "/shorts"
	homeTab   = "/featured"
)

// channelPlaylistPrefixes maps the tab a channel URL names to the playlist
// YouTube keeps of it: every upload (videos, Shorts and livestreams), or the
// long-form videos alone, as the channel's Videos tab lists them.
var channelPlaylistPrefixes = map[string]string{"": "UU", videosTab: "UULF"}

// ChannelScope is which of a channel's recordings a channel URL imports.
type ChannelScope int

const (
	// NotChannel is any URL that names no channel.
	NotChannel ChannelScope = iota
	// ChannelUploads is every upload: videos, Shorts and finished livestreams.
	ChannelUploads
	// ChannelVideos is the long-form videos alone, without Shorts or livestreams.
	ChannelVideos
	// ChannelShorts is the Shorts alone, which cannot be imported yet.
	ChannelShorts
)

// ChannelImportScope says which of a channel's recordings source would
// import, so a creator can confirm it before importing.
func ChannelImportScope(source string) ChannelScope {
	source = strings.TrimSpace(source)
	u, err := url.Parse(source)
	if err != nil || !validCollectionURL(u, source) || u.Query().Has("list") || u.Query().Has("v") {
		return NotChannel
	}
	path, tab, err := parseChannel(u)
	switch {
	case err != nil || path == "":
		return NotChannel
	case tab == videosTab:
		return ChannelVideos
	case tab == shortsTab:
		return ChannelShorts
	}
	return ChannelUploads
}

// errShortsOnly refuses a channel's Shorts tab, as the API does. YouTube's
// playlist of a channel's Shorts lists only the newest hundred, so the older
// ones would never come.
//
//nolint:staticcheck // End-user guidance.
var errShortsOnly = errors.New(
	"Importing only a channel's Shorts isn't available yet. Use the channel URL to import " +
		"every upload, or its /videos URL to leave out Shorts.",
)

// errPackageRefused marks a prepared package the API measured and refused.
// Resending it would be refused again, so it is forgotten and prepared anew.
//
//nolint:revive,staticcheck // End-user guidance.
var errPackageRefused = errors.New(
	"Listenbox couldn't accept this episode's prepared files. The next sync prepares them again.",
)

// splitChannelTab separates a channel path from the tab it names.
func splitChannelTab(path string) (string, string) {
	for _, tab := range []string{videosTab, shortsTab, homeTab} {
		if channel, found := strings.CutSuffix(path, tab); found {
			if tab == homeTab {
				return channel, ""
			}
			return channel, tab
		}
	}
	return path, ""
}

// parseChannel validates a channel URL's ID or handle, returning its canonical
// path and the tab it names. A URL of no channel has no path.
func parseChannel(u *url.URL) (string, string, error) {
	path, tab := splitChannelTab(strings.TrimRight(u.Path, "/"))
	if id, ok := strings.CutPrefix(path, "/channel/"); ok {
		if !validChannelID(id) {
			return "", "", errors.New("invalid YouTube channel ID")
		}
		return "/channel/" + id, tab, nil
	}
	if handle, ok := strings.CutPrefix(path, "/@"); ok {
		if handle == "" || len([]rune(handle)) > 100 {
			return "", "", errors.New("invalid YouTube channel handle")
		}
		for _, c := range handle {
			if !unicode.IsLetter(c) && !unicode.IsNumber(c) && c != '.' && c != '_' && c != '-' {
				return "", "", errors.New("invalid YouTube channel handle")
			}
		}
		return "/@" + url.PathEscape(handle), tab, nil
	}
	return "", "", nil
}

// channelPath is an importable channel URL's canonical path with its tab, or
// "" for a URL of no channel.
func channelPath(u *url.URL) (string, error) {
	path, tab, err := parseChannel(u)
	if err != nil || path == "" {
		return "", err
	}
	if tab == shortsTab {
		return "", errShortsOnly
	}
	return path + tab, nil
}

func validYouTubeID(id string) bool {
	if id == "" {
		return false
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' &&
			c != '-' {
			return false
		}
	}
	return true
}

func validChannelID(id string) bool {
	return len(id) == 24 && strings.HasPrefix(id, "UC") && validYouTubeID(id)
}

func collectionPlaylistID(u *url.URL) string {
	path, tab := splitChannelTab(u.Path)
	if id, ok := strings.CutPrefix(path, "/channel/"); ok && validChannelID(id) {
		if prefix, known := channelPlaylistPrefixes[tab]; known {
			return prefix + id[2:]
		}
	}
	return u.Query().Get("list")
}

// collectionTitle names a podcast after its source: a playlist or a whole
// channel by its title, and a channel's Videos tab by its channel, since
// YouTube titles that playlist just "Videos".
func collectionTitle(u *url.URL, head youtubei.Playlist) (string, error) {
	path, tab := splitChannelTab(u.Path)
	id, channel := strings.CutPrefix(path, "/channel/")
	if !channel || tab == "" {
		return head.Title, nil
	}
	if head.Author == nil || head.Author.ID != id || strings.TrimSpace(head.Author.Name) == "" {
		return "", errors.New("YouTube did not name this playlist's channel")
	}
	return strings.TrimSpace(head.Author.Name), nil
}

var initialDataPattern = regexp.MustCompile(`<script\b[^>]*>\s*(?:var\s+)?ytInitialData\s*=\s*`)

// resolveChannel identifies a handle's channel from its page, keeping the tab
// the URL names; any other collection is already canonical.
func (api *API) resolveChannel(ctx context.Context, collection string) (string, error) {
	u, _ := url.Parse(collection)
	path, tab := splitChannelTab(u.Path)
	if !strings.HasPrefix(path, "/@") {
		return collection, nil
	}
	page := strings.TrimSuffix(collection, tab)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
	if err != nil {
		return "", err
	}
	client := *api.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := api.send(&client, request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("YouTube channel page returned HTTP %d", response.StatusCode)
	}
	raw, err := ReadBounded(response.Body, playerResponseLimit)
	if err != nil {
		return "", fmt.Errorf("read YouTube channel page: %w", err)
	}
	match := initialDataPattern.FindIndex(raw)
	if match == nil {
		return "", errors.New("YouTube channel page has no metadata")
	}
	var data struct {
		Metadata struct {
			Channel struct {
				ID string `json:"externalId"`
			} `json:"channelMetadataRenderer"`
		} `json:"metadata"`
	}
	if err := json.NewDecoder(strings.NewReader(string(raw[match[1]:]))).Decode(&data); err != nil {
		return "", fmt.Errorf("invalid YouTube channel metadata: %w", err)
	}
	if !validChannelID(data.Metadata.Channel.ID) {
		return "", errors.New("YouTube channel metadata has no valid channel ID")
	}
	return "https://www.youtube.com/channel/" + data.Metadata.Channel.ID + tab, nil
}

type ImportEvent struct {
	Stage                 string
	Scan                  *PlaylistScan
	Show                  *p.Show
	Existing              bool
	VideoRemainingSeconds *int64
	// PlanRequired marks a podcast created for a team without a plan: creating
	// it is free, and its episodes import once the team chooses one.
	PlanRequired bool
}

func (e *Engine) Import(
	ctx context.Context,
	api *API,
	source, team, requestedSlug string,
	kind p.ShowSourceKind,
	event func(ImportEvent),
) (p.Show, Report, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	emit := func(value ImportEvent) {
		if event != nil {
			event(value)
		}
	}
	empty := p.Show{}
	var report Report
	source = strings.TrimSpace(source)
	admission, err := api.admitImport(ctx, source, team, requestedSlug, kind, emit)
	if err != nil {
		return empty, report, err
	}
	if admission.existing != nil {
		emit(ImportEvent{Show: admission.existing, Existing: true})
		return *admission.existing, report, nil
	}
	return e.importAdmitted(ctx, api, source, team, requestedSlug, kind, emit, admission)
}

func randomPlaylistSlug() string {
	return "youtube-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
}

func (e *Engine) importVideo(
	ctx context.Context,
	api *API,
	youtube *YouTube,
	journal *Database,
	show, collection string,
	video Video,
	audio bool,
	maxHeight int,
	language, id string,
	transcribed, chaptered func(),
) (string, error) {
	operation, directory, manifest, err := api.resumeImport(ctx, journal, show, video.URL(), collection)
	if err != nil {
		return "", err
	}
	transfer := videoImport{
		engine: e, api: api, youtube: youtube, journal: journal,
		show: show, collection: collection, video: video, audio: audio, maxHeight: maxHeight,
		language: language, id: id, operation: operation, directory: directory, transcribed: transcribed,
		chaptered: chaptered,
	}
	if manifest == nil {
		var reason string
		manifest, reason, err = transfer.prepare(ctx)
		if err != nil || reason != "" {
			return reason, err
		}
	} else if Production != "1" {
		fmt.Fprintf(
			os.Stderr,
			"FFmpeg preparation reused show_slug=%s video_id=%s operation_id=%s\n",
			api.slugs.of(show),
			video.ID,
			operation,
		)
	}
	if err := transfer.upload(ctx, manifest); err != nil {
		if errors.Is(err, errPackageRefused) {
			// The next sync prepares the episode again rather than resend it.
			return "", errors.Join(err, journal.Forget(ctx, api.Config.APIOrigin, show, video.URL()))
		}
		return "", err
	}
	if err := journal.Forget(ctx, api.Config.APIOrigin, show, video.URL()); err != nil {
		return "", err
	}
	return "", nil
}

// resumeImport is where an episode's import goes on from: its operation, its
// folder and, once it is packaged, its package. When the package was deleted
// from the disk, as cleaning tools do, the episode starts over: its unfinished
// upload is cancelled, for Listenbox admits no other while that is open. Lost
// downloads need nothing: each saved range is checked before it is used.
func (api *API) resumeImport(
	ctx context.Context,
	journal *Database,
	show, source, collection string,
) (string, string, *p.CreateEpisodePackage, error) {
	origin := api.Config.APIOrigin
	for {
		operation, err := journal.Operation(ctx, origin, show, source, collection)
		if err != nil {
			return "", "", nil, err
		}
		directory, err := journal.Directory(operation)
		if err != nil {
			return "", "", nil, err
		}
		manifest, err := journal.Prepared(ctx, operation)
		if err != nil || manifest == nil || packageSaved(directory, manifest) {
			return operation, directory, manifest, err
		}
		slog.Info("prepared episode is gone from the disk; starting over", "operation_id", operation)
		session, err := journal.savedSession(ctx, operation)
		if err != nil {
			return "", "", nil, err
		}
		if session != "" {
			if err := api.cancelPackage(ctx, session); err != nil {
				return "", "", nil, err
			}
		}
		if err := journal.Forget(ctx, origin, show, source); err != nil {
			return "", "", nil, err
		}
	}
}

// packageSaved is whether every file a prepared package names is on the disk.
func packageSaved(directory string, manifest *p.CreateEpisodePackage) bool {
	return !slices.ContainsFunc(manifest.Objects, func(object p.PreparedMediaObject) bool {
		info, err := os.Stat(filepath.Join(directory, filepath.FromSlash(object.Name)))
		return err != nil || info.Size() != object.ByteLength
	})
}

// cancelPackage releases an unfinished upload, so that another package can take
// its place. One that is gone already is as good.
func (api *API) cancelPackage(ctx context.Context, sessionID string) error {
	err := api.JSON(ctx, "DELETE", "/s/episode-packages/"+sessionID, nil, nil)
	if failure, ok := errors.AsType[*HTTPError](err); ok && failure.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// upload publishes the prepared package, then its transcript and chapters.
func (t *videoImport) upload(ctx context.Context, manifest *p.CreateEpisodePackage) error {
	// The package has all that is published: what it was made from only takes
	// as much space again until the upload ends.
	for _, name := range []string{packager.SourceVideoName, packager.SourceSmallerName, packager.SourceAudioName} {
		if err := os.RemoveAll(filepath.Join(t.directory, name)); err != nil {
			return err
		}
	}
	segments, total, err := packageUploadPlan(t.directory, manifest)
	if err != nil {
		return err
	}
	t.engine.Downloads.update(t.id, func(item *Download) {
		item.UploadTotal, item.Uploaded = total, 0
		// A package an earlier sync prepared skipped both stages before this one.
		item.Shares.Download, item.Shares.Prepare = 1, 1
	})
	release, err := t.engine.Downloads.acquireStage(ctx, t.id, UploadStage())
	if err != nil {
		return err
	}
	episode, err := t.engine.uploadPackage(ctx, t.api, t.journal, t.directory, *manifest, segments, t.show, t.id)
	release(err)
	if err != nil {
		return err
	}
	t.engine.publishPreparedTranscript(
		ctx,
		t.api,
		t.journal,
		t.directory,
		episode,
		time.UnixMilli(manifest.PublishedAt),
		t.transcribed,
	)
	t.engine.publishPreparedChapters(
		ctx,
		t.api,
		t.journal,
		t.directory,
		episode,
		time.UnixMilli(manifest.PublishedAt),
		t.chaptered,
	)
	return nil
}

func packageInventory(root string, audio bool) ([]p.PreparedMediaObject, error) {
	var objects []p.PreparedMediaObject
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return errors.New("media package contains a non-regular object")
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if name != packager.AudioName && (audio || !strings.HasPrefix(name, "hls/")) {
			return nil
		}
		if packageSegmentName(name) {
			return nil
		}
		contentType := packageContentType(name)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		objects = append(
			objects,
			p.PreparedMediaObject{Name: name, ContentType: contentType, ByteLength: info.Size()},
		)
		return nil
	})
	slices.SortFunc(
		objects,
		func(a, b p.PreparedMediaObject) int { return strings.Compare(a.Name, b.Name) },
	)
	return objects, err
}

var packageRenditionDirectory = regexp.MustCompile(`^hls/[A-Za-z0-9_-]+/$`)

// packageSegmentName reports a normal rendition object. Segments are uploaded
// with single-request PUTs and have no manifest entry: their playlists, which
// are manifest objects, name them.
func packageSegmentName(name string) bool {
	directory, file := path.Split(name)
	if !packageRenditionDirectory.MatchString(directory) {
		return false
	}
	digits, numbered := strings.CutSuffix(file, ".m4s")
	if numbered {
		ordinal, err := strconv.Atoi(digits)
		numbered = err == nil && ordinal >= 0 && len(digits) <= 9 && strconv.Itoa(ordinal) == digits
	}
	return file == packager.InitName || numbered
}

// packageSegments lists the prepared segment objects in a stable order.
// packageUploadPlan returns the package's segments and the bytes of every
// object the upload sends.
func packageUploadPlan(
	root string,
	manifest *p.CreateEpisodePackage,
) ([]p.EpisodePackageSegment, int64, error) {
	segments, err := packageSegments(root)
	if err != nil {
		return nil, 0, err
	}
	total := int64(0)
	for _, object := range manifest.Objects {
		total += object.ByteLength
	}
	for _, segment := range segments {
		total += segment.ByteLength
	}
	return segments, total, nil
}

func packageSegments(root string) ([]p.EpisodePackageSegment, error) {
	var segments []p.EpisodePackageSegment
	hls := filepath.Join(root, "hls")
	err := filepath.WalkDir(hls, func(file string, entry os.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && file == hls {
			return fs.SkipDir
		}
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if !packageSegmentName(name) {
			return nil
		}
		if !entry.Type().IsRegular() {
			return errors.New("media package contains a non-regular object")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		segments = append(segments, p.EpisodePackageSegment{
			Name: name, ContentType: packageContentType(name), ByteLength: info.Size(),
		})
		return nil
	})
	slices.SortFunc(
		segments,
		func(a, b p.EpisodePackageSegment) int { return strings.Compare(a.Name, b.Name) },
	)
	return segments, err
}

// admitPackage reserves the upload of a prepared episode of the podcast with
// this ID.
func (api *API) admitPackage(
	ctx context.Context,
	show string,
	manifest p.CreateEpisodePackage,
) (p.EpisodePackage, error) {
	var session p.EpisodePackage
	err := api.forShow(ctx, show, func(slug string) error {
		manifest.ShowSlug = slug
		return api.JSON(ctx, "POST", "/s/episode-packages", manifest, &session)
	})
	return session, err
}

func (e *Engine) uploadPackage(
	ctx context.Context,
	api *API,
	journal *Database,
	directory string,
	manifest p.CreateEpisodePackage,
	segments []p.EpisodePackageSegment,
	show, id string,
) (string, error) {
	session, err := api.admitPackage(ctx, show, manifest)
	if err != nil {
		return "", err
	}
	if session.Status == completedStatus {
		// Published before: the episode's transcript is not this upload's.
		return "", nil
	}
	if err := journal.Session(ctx, manifest.OperationId, session.UploadSessionId); err != nil {
		return "", err
	}
	if session.PartSize < 5<<20 {
		return "", errors.New("invalid package part size")
	}
	completed := completedPackageObjects(session)
	transfer := packageUpload{
		engine: e, api: api, journal: journal, directory: directory,
		manifest: manifest, id: id, session: session,
	}
	saved, err := transfer.savedBytes(ctx, completed)
	if err != nil {
		return "", err
	}
	pending, savedSegments, err := transfer.pendingSegments(ctx, segments)
	if err != nil {
		return "", err
	}
	e.Downloads.update(id, func(item *Download) {
		item.Uploaded = saved + savedSegments
		item.Shares.Upload = item.sent()
	})
	var group errgroup.Group
	group.SetLimit(maximumPartWorkers)
	for ordinal, object := range manifest.Objects {
		if completed[ordinal] {
			continue
		}
		for n := int64(1); n <= (object.ByteLength+session.PartSize-1)/session.PartSize; n++ {
			number := int32(n)
			group.Go(func() error {
				return transfer.uploadPart(ctx, ordinal, object, number)
			})
		}
	}
	if err := group.Wait(); err != nil {
		return "", err
	}
	if err := transfer.uploadSegments(ctx, pending); err != nil {
		return "", err
	}
	e.Downloads.update(id, func(item *Download) { item.Phase = Publishing() })
	return session.EpisodeId, api.completePackage(ctx, session.UploadSessionId)
}

func validCollectionURL(u *url.URL, source string) bool {
	return len(source) <= 2048 && u.Scheme == httpsScheme &&
		(u.Host == youtubeDomainName || u.Host == youtubeWebHost) && u.User == nil
}

func parseImportSource(source string) (string, string, error) {
	u, err := url.Parse(source)
	if err != nil || !validImportURL(source, u) {
		return "", "", errors.New("invalid YouTube source URL")
	}
	channel, err := channelPath(u)
	if err != nil {
		return "", "", err
	}
	collection := ""
	videoID := ""
	if collectionImportURL(u, channel) {
		collection, err = CollectionSource(source)
		if err != nil {
			return "", "", err
		}
	} else {
		switch {
		case u.Hostname() == "youtu.be":
			videoID = strings.Trim(u.Path, "/")
		case u.Query().Has("v"):
			videoID = u.Query().Get("v")
		case strings.HasPrefix(u.Path, "/shorts/"):
			videoID = strings.TrimPrefix(u.Path, "/shorts/")
		case strings.HasPrefix(u.Path, "/embed/"):
			videoID = strings.TrimPrefix(u.Path, "/embed/")
		}
		if !validVideoID(videoID) {
			return "", "", errors.New("invalid YouTube video ID")
		}
	}
	return collection, videoID, nil
}

func (yt *YouTube) importSnapshot(
	ctx context.Context,
	collection, videoID, source string,
	kind p.ShowSourceKind,
	preparation *ImportEvent,
	emit func(ImportEvent),
) (string, *youtubei.Playlist, PlaylistSnapshot, error) {
	title := ""
	var page *youtubei.Playlist
	var snapshot PlaylistSnapshot
	if collection != "" {
		return yt.importCollectionSnapshot(ctx, collection, kind, preparation, emit)
	}
	media, reason, err := yt.Media(ctx, videoID, source)
	if err != nil {
		return "", nil, PlaylistSnapshot{}, err
	}
	if reason != "" {
		return "", nil, PlaylistSnapshot{}, fmt.Errorf(
			"YouTube playback unavailable: %s",
			reason,
		)
	}
	title = media.Title
	snapshot = PlaylistSnapshot{
		Title:      title,
		ArtworkURL: media.ArtworkURL,
		Present: []Video{
			{
				ID:              videoID,
				Title:           title,
				SourceTitle:     &title,
				DurationSeconds: media.DurationSeconds,
			},
		},
		EstimatedSeconds: media.EstimatedSeconds,
		CanRemove:        true,
	}
	return title, page, snapshot, nil
}

func importShowSlug(requestedSlug, collection, title, source string) (string, bool) {
	showSlug := requestedSlug
	titleSlug := false
	if showSlug == "" {
		if collection != "" {
			showSlug = slug.Make(title)
			if len(showSlug) > maximumShowSlugLength {
				showSlug = strings.TrimRight(showSlug[:63], "-")
			}
			titleSlug = showSlug != ""
		} else {
			hash := sha256.Sum256([]byte(source))
			showSlug = fmt.Sprintf("youtube-%x", hash[:8])
		}
	}
	if showSlug == "" {
		showSlug = randomPlaylistSlug()
	}
	return showSlug, titleSlug
}

func (api *API) createImportShow(
	ctx context.Context,
	source, team, requestedSlug string,
	kind p.ShowSourceKind,
	title string,
	admission importAdmission,
) (p.Show, bool, error) {
	showSlug, titleSlug := importShowSlug(requestedSlug, admission.collection, title, source)
	body := p.CreateShow{
		Id:         "shw_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		TeamId:     team,
		Title:      title,
		Slug:       showSlug,
		SourceKind: kind,
		Language:   "en",
		YoutubeUrl: &admission.canonical,
	}
	var show p.Show
	for {
		err := api.JSON(ctx, "POST", "/s/shows", body, &show)
		if err == nil {
			break
		}
		var failure *HTTPError
		if errors.As(err, &failure) && failure.Status == 409 {
			existing, conflictErr := api.importConflict(ctx, failure, body.TeamId)
			if conflictErr != nil {
				return p.Show{}, false, conflictErr
			}
			if existing != nil {
				return *existing, true, nil
			}
			if titleSlug {
				titleSlug = false
				body.Slug = randomPlaylistSlug()
				continue
			}
		}
		return p.Show{}, false, fmt.Errorf(
			"create podcast %q: %w. If creation completed but its reply was lost, reload your"+
				" podcasts and resume with sync",
			body.Slug,
			err,
		)
	}
	return show, false, nil
}

func (api *API) importConflict(
	ctx context.Context,
	failure *HTTPError,
	team string,
) (*p.Show, error) {
	var shows []p.Show
	var conflict p.PodcastCreationConflict
	if json.Unmarshal(failure.Body, &conflict) == nil &&
		conflict.ShowAlreadyImported != nil {
		existing := conflict.ShowAlreadyImported
		if existing.TeamId != team {
			return nil, errors.New(
				"import conflict returned another team's podcast",
			)
		}
		if err := api.JSON(ctx, "GET", "/s/shows", nil, &shows); err != nil {
			return nil, err
		}
		for _, candidate := range shows {
			if candidate.TeamId == team && candidate.Id == existing.ShowId {
				return &candidate, nil
			}
		}
		return nil, errors.New(
			"existing imported podcast is no longer available; reload your podcasts",
		)
	}
	return nil, nil
}

type videoImport struct {
	engine                             *Engine
	api                                *API
	youtube                            *YouTube
	journal                            *Database
	show, collection                   string
	video                              Video
	audio                              bool
	maxHeight                          int
	language, id, operation, directory string
	transcribed, chaptered             func()
}

func (t *videoImport) prepare(ctx context.Context) (*p.CreateEpisodePackage, string, error) {
	media, reason, err := t.download(ctx)
	if err == nil && reason != "" {
		// Nothing was downloaded for a skipped video, so nothing can resume.
		err = t.journal.Forget(ctx, t.api.Config.APIOrigin, t.show, t.video.URL())
	}
	if err != nil || reason != "" {
		return nil, reason, err
	}
	chapters := t.prepareChapters(ctx, media)
	duration, err := t.prepareMedia(ctx, media, mediaChapters(chapters))
	if err != nil {
		return nil, "", err
	}
	t.prepareTranscript(ctx, media)
	manifest, err := t.checkpoint(ctx, media, duration)
	return manifest, "", err
}

func (t *videoImport) download(ctx context.Context) (*Media, string, error) {
	for _, name := range []string{
		packager.AudioName, "video.mp4", "hls", preparedTranscriptName, preparedChaptersName,
	} {
		if err := os.RemoveAll(filepath.Join(t.directory, name)); err != nil {
			return nil, "", err
		}
	}
	t.engine.Downloads.update(t.id, func(item *Download) { item.Shares.Prepare, item.Shares.Upload = 0, 0 })
	release, err := t.engine.Downloads.acquireStage(ctx, t.id, DownloadStage())
	if err != nil {
		return nil, "", err
	}
	media, reason, err := t.youtube.Media(ctx, t.video.ID, t.collection)
	if err == nil && reason == "" {
		t.engine.Downloads.update(t.id, func(item *Download) {
			item.Title = media.Title
			if media.DurationSeconds != nil {
				item.DurationSeconds = media.DurationSeconds
			}
		})
		err = t.downloadMedia(ctx, media)
	}
	release(err)
	if err != nil {
		return nil, "", err
	}
	if reason != "" {
		return nil, reason, nil
	}

	return media, "", nil
}

// A video's streams' parts of its download when YouTube does not declare their
// lengths.
const (
	undeclaredVideoBytes   = 64
	undeclaredSmallerBytes = 33
	undeclaredAudioBytes   = 3
)

// mediaPart is one stream of an episode and the file it is saved as.
type mediaPart struct {
	stream *MediaStream
	name   string
	// bytes weighs the stream against the episode's others.
	bytes float64
}

// parts are the streams to download, in order. A picture taller than the plan
// delivers is encoded, so nothing smaller is copied under it.
func (t *videoImport) parts(media *Media) []mediaPart {
	if t.audio {
		if media.Audio != nil {
			return []mediaPart{{media.Audio, packager.SourceAudioName, 1}}
		}
		return []mediaPart{{&media.Video, packager.SourceAudioName, 1}}
	}
	parts := []mediaPart{{&media.Video, packager.SourceVideoName, undeclaredVideoBytes}}
	if media.Audio != nil {
		parts = append(parts, mediaPart{media.Audio, packager.SourceAudioName, undeclaredAudioBytes})
	}
	if media.Smaller != nil && media.Video.height <= t.maxHeight {
		parts = append(parts, mediaPart{media.Smaller, packager.SourceSmallerName, undeclaredSmallerBytes})
	}
	if !slices.ContainsFunc(parts, func(part mediaPart) bool { return part.stream.bytes <= 0 }) {
		for i := range parts {
			parts[i].bytes = float64(parts[i].stream.bytes)
		}
	}
	return parts
}

// downloadParts downloads media's streams, and returns the one that failed. An
// episode does without a smaller picture YouTube refuses: the packager makes it.
func (t *videoImport) downloadParts(ctx context.Context, media *Media) (*MediaStream, error) {
	parts := t.parts(media)
	isSmaller := func(part mediaPart) bool { return part.name == packager.SourceSmallerName }
	if !slices.ContainsFunc(parts, isSmaller) {
		// Another attempt may have saved one, and the packager would use it.
		if err := os.RemoveAll(filepath.Join(t.directory, packager.SourceSmallerName)); err != nil {
			return nil, err
		}
	}
	total := 0.0
	for _, part := range parts {
		total += part.bytes
	}
	done := 0.0
	for _, part := range parts {
		t.engine.Downloads.beginStream(t.id, streamSpan{from: done / total, width: part.bytes / total})
		done += part.bytes
		path := filepath.Join(t.directory, part.name)
		err := t.api.download(ctx, *part.stream, path, t.engine.Downloads, t.id, t.journal, t.operation)
		if isSmaller(part) && errors.Is(err, ErrMediaUnavailable) && ctx.Err() == nil {
			err = os.RemoveAll(path)
		}
		if err != nil {
			return part.stream, err
		}
	}
	return nil, nil
}

func (t *videoImport) downloadMedia(ctx context.Context, media *Media) error {
	for {
		refused, err := t.downloadParts(ctx, media)
		if err == nil {
			t.engine.Downloads.advance(t.id, DownloadStage(), 1)
			return nil
		}
		if !errors.Is(err, ErrMediaUnavailable) || ctx.Err() != nil {
			return err
		}
		fallback, fallbackErr := t.youtube.FallbackMedia(ctx, t.video.ID, media, refused)
		if fallbackErr != nil {
			return fallbackErr
		}
		if !fallback {
			return err
		}
	}
}

// preparationDiagnostics shows how media was prepared, except in releases.
func preparationDiagnostics() io.Writer {
	if Production == "1" {
		return nil
	}
	return os.Stderr
}

// gpuFailed notes an episode the CPU packages after the GPU couldn't.
func (t *videoImport) gpuFailed(err error) {
	slog.Warn("GPU packaging failed", "item", t.id, "error", err)
	if t.engine.GPUFailed != nil {
		t.engine.GPUFailed(err)
	}
}

// packageMedia packages the downloaded media and returns its duration in seconds.
func (t *videoImport) packageMedia(ctx context.Context, media *Media, chapters []packager.Chapter) (int64, error) {
	if !t.audio {
		return packager.PrepareVideo(
			ctx,
			t.directory,
			media.Audio != nil,
			t.maxHeight,
			t.language,
			chapters,
			preparationDiagnostics(),
			func(share float64) { t.engine.Downloads.advance(t.id, PrepareStage(), share) },
			t.gpuFailed,
		)
	}
	prepared := filepath.Join(t.directory, packager.AudioName)
	err := packager.PrepareAudio(
		ctx,
		filepath.Join(t.directory, packager.SourceAudioName),
		prepared,
		chapters,
		preparationDiagnostics(),
	)
	if err != nil {
		return 0, err
	}
	return packager.MediaDuration(prepared)
}

func (t *videoImport) prepareMedia(ctx context.Context, media *Media, chapters []packager.Chapter) (int64, error) {
	release, err := t.engine.Downloads.acquireStage(ctx, t.id, PrepareStage())
	if err != nil {
		return 0, err
	}
	started := time.Now()
	if Production != "1" {
		fmt.Fprintf(
			os.Stderr,
			"FFmpeg preparation started show_slug=%s video_id=%s operation_id=%s kind=%s title=%q\n",
			t.api.slugs.of(t.show),
			t.video.ID,
			t.operation,
			map[bool]string{true: "audio", false: "video"}[t.audio],
			media.Title,
		)
	}
	duration, err := t.packageMedia(ctx, media, chapters)
	if Production != "1" {
		result := "success"
		if err != nil {
			result = "failed"
		}
		fmt.Fprintf(
			os.Stderr,
			"FFmpeg preparation finished show_slug=%s video_id=%s operation_id=%s elapsed_ms="+
				"%d result=%s media_duration_seconds=%d error=%v\n",
			t.api.slugs.of(t.show),
			t.video.ID,
			t.operation,
			time.Since(started).Milliseconds(),
			result,
			duration,
			err,
		)
	}
	release(err)
	if err != nil {
		return 0, err
	}
	t.engine.Downloads.advance(t.id, PrepareStage(), 1)

	return duration, nil
}

func (t *videoImport) checkpoint(
	ctx context.Context,
	media *Media,
	duration int64,
) (*p.CreateEpisodePackage, error) {
	objects, err := packageInventory(t.directory, t.audio)
	if err != nil {
		return nil, err
	}
	prepared := p.CreateEpisodePackage{
		ShowSlug:        t.api.slugs.of(t.show),
		SourceUrl:       t.video.URL(),
		YoutubeUrl:      t.collection,
		OperationId:     t.operation,
		Title:           media.Title,
		Description:     &media.Description,
		DurationSeconds: duration,
		PublishedAt:     media.PublishedAt,
		Objects:         objects,
	}
	for _, object := range objects {
		if err := durableSync(filepath.Join(t.directory, filepath.FromSlash(object.Name))); err != nil {
			return nil, err
		}
	}
	if err := t.journal.SavePrepared(ctx, prepared); err != nil {
		return nil, err
	}
	return &prepared, nil
}

type packageUpload struct {
	engine        *Engine
	api           *API
	journal       *Database
	directory, id string
	manifest      p.CreateEpisodePackage
	session       p.EpisodePackage
}

func (t *packageUpload) savedBytes(ctx context.Context, completed map[int]bool) (int64, error) {
	saved := int64(0)
	for ordinal, object := range t.manifest.Objects {
		if completed[ordinal] {
			saved += object.ByteLength
			continue
		}
		count := (object.ByteLength + t.session.PartSize - 1) / t.session.PartSize
		for n := int64(1); n <= count; n++ {
			has, err := t.journal.HasPart(ctx, t.manifest.OperationId, ordinal, int32(n))
			if err != nil {
				return 0, err
			}
			if has {
				saved += min(t.session.PartSize, object.ByteLength-(n-1)*t.session.PartSize)
			}
		}
	}
	return saved, nil
}

func (t *packageUpload) uploadPart(
	ctx context.Context,
	ordinal int,
	object p.PreparedMediaObject,
	number int32,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	has, err := t.journal.HasPart(ctx, t.manifest.OperationId, ordinal, number)
	if err != nil || has {
		return err
	}
	signed, err := t.signedPart(ctx, ordinal, number)
	if err != nil {
		return err
	}
	offset := (int64(number) - 1) * t.session.PartSize
	length := min(t.session.PartSize, object.ByteLength-offset)
	if _, err := t.api.UploadPart(
		ctx,
		filepath.Join(t.directory, filepath.FromSlash(object.Name)),
		offset,
		length,
		"PUT",
		signed.UploadUrl,
		func(n int64) { t.engine.Downloads.uploadProgress(t.id, n) },
	); err != nil {
		return err
	}
	return t.journal.SavePart(ctx, t.manifest.OperationId, ordinal, number)
}

func (t *packageUpload) signedPart(
	ctx context.Context,
	ordinal int,
	number int32,
) (*p.PresignedEpisodeUploadPart, error) {
	var signed *p.PresignedEpisodeUploadPart
	for _, upload := range t.session.Uploads {
		if upload.ObjectIndex == int64(ordinal) {
			for _, part := range upload.Parts {
				if part.PartNumber == number &&
					part.ExpiresAt > t.api.Clock.Now().Add(signatureMargin).UnixMilli() {
					part := part
					signed = &part
					break
				}
			}
		}
	}
	if signed == nil {
		var refreshed p.PresignedEpisodeUploadParts
		if err := t.api.JSON(
			ctx,
			"POST",
			fmt.Sprintf(
				"/s/episode-packages/%s/objects/%d/parts",
				t.session.UploadSessionId,
				ordinal,
			),
			p.PresignEpisodeUploadSessionParts{PartNumbers: []int32{number}},
			&refreshed,
		); err != nil {
			return nil, err
		}
		if len(refreshed.Parts) != 1 || refreshed.Parts[0].PartNumber != number {
			return nil, errors.New("invalid signed package part")
		}
		signed = &refreshed.Parts[0]
	}
	return signed, nil
}

// packageSegmentBatch bounds how many segment URLs are signed at once, so a
// batch uploads well within the signatures' lifetime.
const packageSegmentBatch = 32

// pendingSegments returns the segments this session has not stored yet and
// the bytes of those it already has.
func (t *packageUpload) pendingSegments(
	ctx context.Context,
	segments []p.EpisodePackageSegment,
) ([]p.EpisodePackageSegment, int64, error) {
	pending := make([]p.EpisodePackageSegment, 0, len(segments))
	saved := int64(0)
	for _, segment := range segments {
		has, err := t.journal.HasSegment(ctx, t.manifest.OperationId, segment.Name)
		if err != nil {
			return nil, 0, err
		}
		if has {
			saved += segment.ByteLength
		} else {
			pending = append(pending, segment)
		}
	}
	return pending, saved, nil
}

func (t *packageUpload) uploadSegments(ctx context.Context, segments []p.EpisodePackageSegment) error {
	for batch := range slices.Chunk(segments, packageSegmentBatch) {
		var signed p.PresignedEpisodePackageSegments
		if err := t.api.JSON(
			ctx,
			"POST",
			fmt.Sprintf("/s/episode-packages/%s/segments", t.session.UploadSessionId),
			p.PresignEpisodePackageSegments{Segments: batch},
			&signed,
		); err != nil {
			return err
		}
		if len(signed.Segments) != len(batch) {
			return errors.New("invalid signed package segments")
		}
		var group errgroup.Group
		group.SetLimit(maximumPartWorkers)
		for index, segment := range batch {
			upload := signed.Segments[index]
			if upload.Name != segment.Name {
				return errors.New("invalid signed package segment")
			}
			group.Go(func() error {
				if err := t.api.UploadObject(
					ctx,
					filepath.Join(t.directory, filepath.FromSlash(segment.Name)),
					segment.ContentType,
					upload.Method,
					upload.UploadUrl,
					func(n int64) { t.engine.Downloads.uploadProgress(t.id, n) },
				); err != nil {
					return err
				}
				return t.journal.SaveSegment(ctx, t.manifest.OperationId, segment.Name)
			})
		}
		if err := group.Wait(); err != nil {
			return err
		}
	}
	return nil
}

func packageContentType(name string) string {
	contentType := mp4ContentType
	if strings.HasSuffix(name, ".m3u8") {
		contentType = "application/vnd.apple.mpegurl"
	} else if name == packager.AudioName || strings.HasPrefix(name, "hls/audio/") {
		contentType = "audio/mp4"
	}
	return contentType
}

// validateImportPlan refuses a video import its team's plan does not cover. A
// team without a plan still creates the podcast, which imports nothing until
// the team chooses one.
func validateImportPlan(capacity p.ImportCapacity, kind p.ShowSourceKind) error {
	if capacity.HasActiveSubscription && kind == p.ShowSourceKindVideo && !capacity.VideoAllowed {
		return &HTTPError{
			Status: http.StatusPaymentRequired,
			Message: "A video podcast plan is required to import this playlist as video. Upgrade your " +
				"plan, then try again.",
		}
	}
	return nil
}

func validImportURL(source string, u *url.URL) bool {
	return len(source) <= 2048 && IsYouTubeSource(source) && u.Scheme == httpsScheme &&
		u.User == nil && u.Port() == ""
}

func completedPackageObjects(session p.EpisodePackage) map[int]bool {
	completed := make(map[int]bool)
	for _, upload := range session.Uploads {
		if len(upload.Parts) == 0 {
			completed[int(upload.ObjectIndex)] = true
		}
	}
	return completed
}

func (yt *YouTube) importCollectionSnapshot(
	ctx context.Context,
	collection string,
	kind p.ShowSourceKind,
	preparation *ImportEvent,
	emit func(ImportEvent),
) (string, *youtubei.Playlist, PlaylistSnapshot, error) {
	var snapshot PlaylistSnapshot
	var page *youtubei.Playlist
	var title string
	cu, _ := url.Parse(collection)
	head, err := yt.PlaylistHead(ctx, collectionPlaylistID(cu))
	if err != nil {
		return "", nil, PlaylistSnapshot{}, err
	}
	title, err = collectionTitle(cu, head)
	if err != nil {
		return "", nil, PlaylistSnapshot{}, err
	}
	if kind == p.ShowSourceKindVideo {
		snapshot, err = yt.CompletePlaylist(ctx, head, func(scan PlaylistScan) {
			preparation.Stage = "scanning_playlist"
			preparation.Scan = &scan
			emit(*preparation)
		})
		if err != nil {
			return "", nil, PlaylistSnapshot{}, err
		}
	} else {
		page = &head
	}
	return title, page, snapshot, nil
}

type importAdmission struct {
	collection, videoID, canonical string
	capacity                       p.ImportCapacity
	existing                       *p.Show
}

func (api *API) admitImport(
	ctx context.Context,
	source, team, requestedSlug string,
	kind p.ShowSourceKind,
	emit func(ImportEvent),
) (importAdmission, error) {
	collection, videoID, err := parseImportSource(source)
	if err != nil {
		return importAdmission{}, err
	}
	if requestedSlug != "" {
		if _, err := Slug(requestedSlug); err != nil {
			return importAdmission{}, err
		}
	}
	emit(ImportEvent{Stage: "checking_plan"})
	shows, capacity, err := api.importPlan(ctx, team)
	if err != nil {
		return importAdmission{}, err
	}
	if collection != "" {
		collection, err = api.resolveChannel(ctx, collection)
		if err != nil {
			return importAdmission{}, err
		}
	}
	canonical := collection
	if canonical == "" {
		canonical = "https://www.youtube.com/watch?v=" + videoID
	}
	existing, err := existingImportedShow(shows, team, canonical, requestedSlug)
	if err != nil {
		return importAdmission{}, err
	}
	if existing != nil {
		return importAdmission{existing: existing}, nil
	}
	if err := validateImportPlan(capacity, kind); err != nil {
		return importAdmission{}, err
	}
	return importAdmission{
		collection: collection,
		videoID:    videoID,
		canonical:  canonical,
		capacity:   capacity,
	}, nil
}

func (api *API) importPlan(ctx context.Context, team string) ([]p.Show, p.ImportCapacity, error) {
	var shows []p.Show
	var capacity p.ImportCapacity
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error { return api.JSON(groupCtx, "GET", "/s/shows", nil, &shows) })
	group.Go(func() error {
		return api.JSON(
			groupCtx,
			"GET",
			"/s/import-capacity?team_id="+url.QueryEscape(team),
			nil,
			&capacity,
		)
	})
	if err := group.Wait(); err != nil {
		return shows, capacity, err
	}
	return shows, capacity, nil
}

func existingImportedShow(shows []p.Show, team, canonical, requestedSlug string) (*p.Show, error) {
	for _, show := range shows {
		if show.TeamId == team && stringValue(show.Youtube.Url) == canonical {
			return &show, nil
		}
		if requestedSlug != "" && show.Slug == requestedSlug {
			//nolint:revive,staticcheck // Preserve existing end-user guidance.
			return nil, fmt.Errorf(
				"Podcast %q already exists. Use sync to resume an imported podcast, or choose a new slug.",
				requestedSlug,
			)
		}
	}
	return nil, nil
}

func collectionImportURL(u *url.URL, channel string) bool {
	return u.Query().Has("list") || u.Path == "/playlist" || channel != ""
}

func (api *API) completePackage(ctx context.Context, sessionID string) error {
	var completedSession p.EpisodePackage
	err := api.JSON(ctx, "POST", "/s/episode-packages/"+sessionID+"/complete", nil, &completedSession)
	if failure, ok := errors.AsType[*HTTPError](err); ok && failure.Status == http.StatusBadRequest {
		// The API measured the package and refused it, and it would refuse it
		// again: release its reservation so a package prepared afresh can
		// take its place.
		return errors.Join(errPackageRefused, err, api.cancelPackage(ctx, sessionID))
	}
	if err != nil {
		return err
	}
	if completedSession.Status != completedStatus {
		return errors.New("prepared media did not complete")
	}
	return nil
}

func importPreparation(kind p.ShowSourceKind, capacity p.ImportCapacity) ImportEvent {
	preparation := ImportEvent{Stage: "reading_playlist"}
	if kind == p.ShowSourceKindVideo {
		preparation.VideoRemainingSeconds = &capacity.VideoRemainingSeconds
	}
	return preparation
}

func validateImportStorage(kind p.ShowSourceKind, snapshot PlaylistSnapshot, capacity p.ImportCapacity) error {
	if kind == p.ShowSourceKindVideo && snapshot.EstimatedSeconds > capacity.VideoRemainingSeconds {
		return &HTTPError{
			Status: http.StatusPaymentRequired,
			Message: fmt.Sprintf(
				"This playlist needs about %.2f hours of video storage. Your team has %.2f hours "+
					"available. Upgrade your plan, then try again.",
				float64(snapshot.EstimatedSeconds)/secondsPerHour,
				float64(capacity.VideoRemainingSeconds)/secondsPerHour,
			),
		}
	}
	return nil
}

func (e *Engine) syncImportedShow(
	ctx context.Context,
	api *API,
	show string,
	page *youtubei.Playlist,
	snapshot PlaylistSnapshot,
	youtube *YouTube,
	admission importAdmission,
) (Report, error) {
	var err error
	if page != nil {
		snapshot, err = youtube.CompletePlaylist(ctx, *page, nil)
		if err != nil {
			return Report{}, err
		}
	}
	return e.sync(
		ctx,
		api,
		show,
		&snapshot,
		youtube,
		admission.canonical,
		int(admission.capacity.VideoMaxHeight),
	)
}

func (e *Engine) importAdmitted(
	ctx context.Context,
	api *API,
	source, team, requestedSlug string,
	kind p.ShowSourceKind,
	emit func(ImportEvent),
	admission importAdmission,
) (p.Show, Report, error) {
	empty := p.Show{}
	var report Report
	collection, videoID := admission.collection, admission.videoID
	capacity := admission.capacity
	preparation := importPreparation(kind, capacity)
	emit(preparation)
	youtube, err := NewYouTube(ctx, api)
	if err != nil {
		return empty, report, err
	}
	defer youtube.Close()
	title, page, snapshot, err := youtube.importSnapshot(
		ctx,
		collection,
		videoID,
		source,
		kind,
		&preparation,
		emit,
	)
	if err != nil {
		return empty, report, err
	}
	if capacity.HasActiveSubscription {
		if err := validateImportStorage(kind, snapshot, capacity); err != nil {
			return empty, report, err
		}
	}
	preparation.Stage = "creating_podcast"
	emit(preparation)
	show, existing, err := api.createImportShow(ctx, source, team, requestedSlug, kind, title, admission)
	if err != nil {
		return empty, report, err
	}
	if existing {
		emit(ImportEvent{Show: &show, Existing: true})
		return show, report, nil
	}
	if !capacity.HasActiveSubscription {
		emit(ImportEvent{Show: &show, PlanRequired: true})
		return show, report, nil
	}
	api.slugs.learn(show)
	emit(ImportEvent{Show: &show})
	report, err = e.syncImportedShow(ctx, api, show.Id, page, snapshot, youtube, admission)
	if err != nil {
		//nolint:staticcheck // Preserve existing end-user guidance.
		return show, report, fmt.Errorf(
			"Podcast %q was created. Resume it with sync: %w",
			show.Slug,
			err,
		)
	}
	return show, report, nil
}
