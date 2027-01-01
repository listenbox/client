package youtubei

import (
	"context"
	"encoding/json"
	"errors"
	"math"
)

type Client struct{ value string }

func Web() Client               { return Client{"WEB"} }
func MobileWeb() Client         { return Client{"MWEB"} }
func EmbeddedWeb() Client       { return Client{"WEB_EMBEDDED"} }
func CreatorWeb() Client        { return Client{"WEB_CREATOR"} }
func VisionOS() Client          { return Client{"VISIONOS"} }
func TV() Client                { return Client{"TV"} }
func (c Client) String() string { return c.value }

type Thumbnail struct {
	URL    string  `json:"url"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// PlaylistItem is a playlist's entry. A Short in a grid, which YouTube has a
// lockup of its own for, is a LockupView of a SHORT, as in any other playlist.
type PlaylistItem struct {
	Type            string   `json:"type"`
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	SourceTitle     *string  `json:"source_title"`
	DurationSeconds float64  `json:"duration_seconds"`
	IsPlayable      bool     `json:"is_playable"`
	ContentType     string   `json:"content_type"`
	DurationBadges  []string `json:"duration_badges"`
	Upcoming        *int64   `json:"upcoming_ms"`
}

func (item *PlaylistItem) UnmarshalJSON(raw []byte) error {
	type value PlaylistItem
	if err := json.Unmarshal(raw, (*value)(item)); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if string(fields["duration_seconds"]) == "null" {
		item.DurationSeconds = math.NaN()
	}
	return nil
}

type PlaylistAlert struct {
	Type      string `json:"type"`
	AlertType string `json:"alert_type"`
}

// PlaylistAuthor is the channel YouTube names as a playlist's owner.
type PlaylistAuthor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Playlist struct {
	owner      *Engine
	Handle     int             `json:"handle"`
	Title      string          `json:"title"`
	Author     *PlaylistAuthor `json:"author"`
	Thumbnails []Thumbnail     `json:"thumbnails"`
	Items      []PlaylistItem  `json:"items"`
	Alerts     []PlaylistAlert `json:"alerts"`
	// TotalItems is the first page's count of the playlist's videos, as its
	// sidebar words it ("527 videos"); "N/A" when YouTube shows none.
	TotalItems      string `json:"total_items"`
	HasContinuation bool   `json:"has_continuation"`
	IsComplete      bool   `json:"is_complete"`
	// IsShortsGrid is how YouTube shows a playlist of Shorts alone: about a
	// hundred of them, and no more pages, however many it holds.
	IsShortsGrid bool `json:"is_shorts_grid"`
}
type BasicInfo struct {
	ID               string      `json:"id"`
	Title            string      `json:"title"`
	Duration         *float64    `json:"duration"`
	ShortDescription string      `json:"short_description"`
	Thumbnail        []Thumbnail `json:"thumbnail"`
	IsLive           bool        `json:"is_live"`
	IsUpcoming       bool        `json:"is_upcoming"`
}
type PlayabilityStatus struct {
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	Subreason string `json:"subreason"`
}
type AudioTrack struct {
	AudioIsDefault bool   `json:"audio_is_default"`
	ID             string `json:"id"`
}
type Format struct {
	owner           *Engine
	Handle          int         `json:"handle"`
	ITag            int         `json:"itag"`
	MimeType        string      `json:"mime_type"`
	Bitrate         float64     `json:"bitrate"`
	Width           *float64    `json:"width"`
	Height          *float64    `json:"height"`
	FPS             *float64    `json:"fps"`
	ContentLength   *float64    `json:"content_length"`
	HasAudio        bool        `json:"has_audio"`
	HasVideo        bool        `json:"has_video"`
	IsTypeOTF       bool        `json:"is_type_otf"`
	DRMFamilies     []string    `json:"drm_families"`
	AudioTrack      *AudioTrack `json:"audio_track"`
	URL             string      `json:"url"`
	Cipher          string      `json:"cipher"`
	SignatureCipher string      `json:"signature_cipher"`
}

// CaptionTrack is one of the caption tracks a player response lists: its
// captioner's, or YouTube's speech recognition's when Kind is "asr".
type CaptionTrack struct {
	BaseURL      string `json:"base_url"`
	LanguageCode string `json:"language_code"`
	Kind         string `json:"kind"`
	VSSID        string `json:"vss_id"`
}

// ChapterMarkers are one set of chapters a watch page's player bar marks,
// such as the creator's (DESCRIPTION_CHAPTERS) or YouTube's own
// (AUTO_CHAPTERS).
type ChapterMarkers struct {
	Key      string    `json:"key"`
	Chapters []Chapter `json:"chapters"`
}

// Chapter is one chapter of a player bar's markers.
type Chapter struct {
	Title   string  `json:"title"`
	StartMS float64 `json:"start_ms"`
}

type VideoInfo struct {
	BasicInfo         BasicInfo          `json:"basic_info"`
	PlayabilityStatus *PlayabilityStatus `json:"playability_status"`
	PublishDate       string             `json:"publish_date"`
	UploadDate        string             `json:"upload_date"`
	CPN               string             `json:"cpn"`
	Formats           []Format           `json:"formats"`
	Captions          []CaptionTrack     `json:"captions"`
}

func (format *Format) UnmarshalJSON(raw []byte) error {
	type value Format
	if err := json.Unmarshal(raw, (*value)(format)); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if string(fields["content_length"]) == "null" {
		nan := math.NaN()
		format.ContentLength = &nan
	}
	return nil
}

type Session struct {
	UserAgent         string `json:"user_agent"`
	VisionOSUserAgent string `json:"visionos_user_agent"`
	TVUserAgent       string `json:"tv_user_agent"`
}
type SessionOptions struct {
	Lang                    string `json:"lang,omitempty"`
	Location                string `json:"location,omitempty"`
	Timezone                string `json:"timezone,omitempty"`
	Cookie                  string `json:"cookie,omitempty"`
	GenerateSessionLocally  bool   `json:"generate_session_locally"`
	FailFast                bool   `json:"fail_fast"`
	RetrievePlayer          bool   `json:"retrieve_player"`
	RetrieveInnertubeConfig bool   `json:"retrieve_innertube_config"`
}

func (e *Engine) Initialize(ctx context.Context, options SessionOptions) (Session, error) {
	var result Session
	err := e.Call(ctx, `__bridge.initialize`, options, &result)
	return result, err
}

func (e *Engine) PlaylistHead(ctx context.Context, id string) (Playlist, error) {
	var result Playlist
	err := e.Call(ctx, `__bridge.playlistHead`, id, &result)
	result.owner = e
	return result, err
}

func (e *Engine) Continuation(ctx context.Context, page Playlist) (Playlist, error) {
	if page.owner != nil && page.owner != e {
		return Playlist{}, errors.New("playlist belongs to a different YouTube runtime")
	}
	var result Playlist
	err := e.Call(ctx, `__bridge.continuation`, page.Handle, &result)
	result.owner = e
	return result, err
}

func (e *Engine) VideoInfo(ctx context.Context, id string, client Client) (VideoInfo, error) {
	var result VideoInfo
	err := e.Call(
		ctx,
		`__bridge.videoInfo`,
		map[string]string{"id": id, "client": client.String()},
		&result,
	)
	for i := range result.Formats {
		result.Formats[i].owner = e
	}
	return result, err
}

// ChapterMarkers are the chapter sets the video's watch page marks on its
// player bar, from YouTube.js's next request; none when it marks none.
func (e *Engine) ChapterMarkers(ctx context.Context, id string) ([]ChapterMarkers, error) {
	var result []ChapterMarkers
	err := e.Call(ctx, `__bridge.chapterMarkers`, map[string]string{"id": id}, &result)
	return result, err
}

// CaptionText is what a caption track says, as format (json3, srv3, vtt…),
// fetched through YouTube.js's fetch as its text sets are: the HTTP status,
// and the text when it is a success.
func (e *Engine) CaptionText(ctx context.Context, track CaptionTrack, format string) (int, string, error) {
	var result struct {
		Status int    `json:"status"`
		Text   string `json:"text"`
	}
	err := e.Call(
		ctx,
		`__bridge.captionText`,
		map[string]string{"base_url": track.BaseURL, "format": format},
		&result,
	)
	return result.Status, result.Text, err
}

func (e *Engine) Decipher(ctx context.Context, format Format) (string, error) {
	if format.owner != nil && format.owner != e {
		return "", errors.New("format belongs to a different YouTube runtime")
	}
	var result string
	err := e.Call(ctx, `__bridge.decipher`, format.Handle, &result)
	return result, err
}

//nolint:lll // Preserve embedded JavaScript, vector assets or independent wire fixtures verbatim.
const bindings = `
const __handles = new Map();let __nextHandle=0;let __innertube;
const __retain=value=>{const id=++__nextHandle;__handles.set(id,value);return id};
const __text=value=>value?.text??null;
const __playability=status=>{if(!status)return null;const screen=status.error_screen;const message=screen?.content??screen;return {status:status.status,reason:status.reason??'',subreason:message?.subreason?.toString()??message?.reason?.toString()??''}};
const __playlist=page=>({
  handle:__retain(page),title:page.info?.title??'',thumbnails:page.info?.thumbnails??[],
  author:page.info?.author?{id:page.info.author.id??'',name:page.info.author.name??''}:null,
  has_continuation:page.has_continuation,is_complete:page.is_complete,is_shorts_grid:!!page.memo?.get('RichGrid')?.length,total_items:page.info?.total_items??'',
  alerts:Array.from(page.page?.alerts??[],a=>({type:a.type,alert_type:a.alert_type})),
  items:Array.from(page.items,n=>{
    if(n.type==='PlaylistVideo')return {type:n.type,id:n.id,title:n.title.toString(),source_title:__text(n.title),is_playable:n.is_playable,duration_seconds:n.duration?.seconds??0,upcoming_ms:n.upcoming?.getTime()};
    if(n.type==='LockupView')return {type:n.type,id:n.content_id,title:n.metadata?.title?.toString()??'',source_title:__text(n.metadata?.title),content_type:n.content_type,duration_badges:Array.from(n.content_image?.overlays??[]).flatMap(o=>Array.from(o.badges??[],b=>b.text).filter(Boolean))};
    if(n.type==='ShortsLockupView')return {type:'LockupView',content_type:'SHORT',id:n.on_tap_endpoint?.payload?.videoId??'',title:n.overlay_metadata?.primary_text?.toString()??'',source_title:__text(n.overlay_metadata?.primary_text)};
    return {type:n.type};
  })
});
globalThis.__bridge={
  async initialize(options){
    const data=new Map();class Cache{get cache_dir(){return ''}async get(k){return data.get(k)}async set(k,v){data.set(k,v)}async remove(k){data.delete(k)}}
    YouTubeJS.Platform.load({...YouTubeJS.Platform.shim,runtime:'unknown',Cache,eval:(data,env)=>Function(...Object.keys(env),data.output)(...Object.values(env))});
    __innertube=await YouTubeJS.Innertube.create({...options,cache:new YouTubeJS.UniversalCache(false),fetch});
    return {user_agent:__innertube.session.user_agent,visionos_user_agent:YouTubeJS.Constants.CLIENTS.VISIONOS.USER_AGENT,tv_user_agent:YouTubeJS.Constants.CLIENTS.TV.USER_AGENT};
  },
  async playlistHead(id){const response=await __innertube.actions.execute('/browse',{browseId:'VL'+id,params:'wgYCCAA='});return __playlist(new YouTubeJS.YT.Playlist(__innertube.actions,response,false))},
  async continuation(handle){const page=__handles.get(handle);__handles.delete(handle);return __playlist(await page.getContinuation())},
  async videoInfo({id,client}){
    const info=await __innertube.getBasicInfo(id,{client});
    const formats=[...(info.streaming_data?.formats??[]),...(info.streaming_data?.adaptive_formats??[])];
    const micro=info.page[0].microformat;
    return {basic_info:info.basic_info,playability_status:__playability(info.playability_status),publish_date:micro?.publish_date??'',upload_date:micro?.upload_date??'',cpn:info.cpn,
      captions:Array.from(info.captions?.caption_tracks??[],t=>({base_url:t.base_url??'',language_code:t.language_code??'',kind:t.kind??'',vss_id:t.vss_id??''})),
      formats:formats.map(f=>({handle:__retain(f),itag:f.itag,mime_type:f.mime_type,bitrate:f.bitrate,width:f.width,height:f.height,fps:f.fps,content_length:f.content_length,has_audio:f.has_audio,has_video:f.has_video,is_type_otf:f.is_type_otf,drm_families:f.drm_families,audio_track:f.audio_track,url:f.url,cipher:f.cipher,signature_cipher:f.signature_cipher}))};
  },
  async chapterMarkers({id}){
    const next=await __innertube.actions.execute('/next',{videoId:id,parse:true});
    const bar=next.player_overlays?.item()?.decorated_player_bar?.player_bar;
    return Array.from(bar?.markers_map??[],m=>({key:m.marker_key??'',
      chapters:Array.from(m.value?.chapters??[],c=>({title:c.title?.text??'',start_ms:c.time_range_start_millis??0}))}));
  },
  async captionText({base_url,format}){
    // The address is signed: its query stays as written, less the format it names.
    const at=base_url.indexOf('?');const query=at<0?[]:base_url.slice(at+1).split('&').filter(p=>p&&!['fmt','format','xosf'].includes(p.split('=',1)[0]));
    const response=await __innertube.session.http.fetch_function((at<0?base_url:base_url.slice(0,at))+'?'+[...query,'fmt='+format].join('&'),{method:'GET'});
    return {status:response.status,text:response.ok?await response.text():''};
  },
  async decipher(handle){const format=__handles.get(handle);if(!format)throw new Error('Released upstream format');if((format.cipher||format.signature_cipher||(format.url&&new URL(format.url).searchParams.has('n')))&&!__innertube.session.player){__innertube.session.player=await YouTubeJS.Player.create(__innertube.session.cache,fetch)}return format.decipher(__innertube.session.player)}
};
`
