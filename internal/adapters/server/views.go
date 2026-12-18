package server

import (
	"os"

	"github.com/multiversectl/multiversectl/internal/app"
	"github.com/multiversectl/multiversectl/internal/domain"
)

// The JSON the UI reads. These are written for the page, not borrowed from the
// app types: the page is a client with its own lifetime, and what it is shown
// should not change shape because a use case's struct did.

type catalogView struct {
	Root     nodeView `json:"root"`
	Installs int      `json:"installed"`
}

// locView is where something lives, for the page to draw with the platform's own
// icon: the notation is computed here, once, so the page does not parse URLs.
type locView struct {
	Platform string `json:"platform"`
	Short    string `json:"short"`
	Path     string `json:"path"`
	Host     string `json:"host,omitempty"`
	Ref      string `json:"ref,omitempty"`
	URL      string `json:"url,omitempty"`
}

func locOf(l domain.Location) *locView {
	if l.Platform == "" {
		return nil
	}
	home, _ := os.UserHomeDir()
	return &locView{Platform: string(l.Platform), Short: l.Short(home), Path: l.Path, Host: l.Host, Ref: l.Ref, URL: l.URL}
}

type nodeView struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Kind        string `json:"kind"` // catalog or multiverse
	Repo        string `json:"repo,omitempty"`
	Ref         string `json:"ref,omitempty"`
	File        string `json:"file,omitempty"`
	InstalledAs string `json:"installedAs,omitempty"`
	Unavailable string `json:"unavailable,omitempty"`
	// Stale is why it could not be refreshed and is shown as last fetched.
	Stale string `json:"stale,omitempty"`
	// Ignored says this machine leaves it out: it is not read or offered.
	Ignored bool `json:"ignored,omitempty"`
	// Loc is where the node lives and Within the file inside it, when that is
	// not the default: two catalogs in one repository differ only by it.
	Loc      *locView   `json:"loc,omitempty"`
	Within   string     `json:"within,omitempty"`
	Children []nodeView `json:"children,omitempty"`
}

// catalogProgress is one step of reading a catalog repository, pushed to the
// page while a fetch runs so each one shows its own state.
type catalogProgress struct {
	Repo   string `json:"repo"`
	Ref    string `json:"ref,omitempty"`
	Phase  string `json:"phase"` // fetching, done, stale or unavailable
	Detail string `json:"detail,omitempty"`
	Millis int64  `json:"ms,omitempty"`
}

// planView is what installing a catalog path would set up, for the page to show
// before it does: each multiverse, where it would live, and why one is skipped.
type planView struct {
	Targets []planTarget `json:"targets"`
}

type planTarget struct {
	Name string `json:"name"`
	Root string `json:"root"`
	// Path is where it is in the catalog, which is how the page leaves one out.
	Path    string `json:"path,omitempty"`
	Skip    string `json:"skip,omitempty"`
	Renamed string `json:"renamed,omitempty"`
}

type fleetView struct {
	Multiverses []fleetMultiverse `json:"multiverses"`
	Error       string            `json:"error,omitempty"`
}

type fleetMultiverse struct {
	Name      string         `json:"name"`
	Root      string         `json:"root"`
	Universes []universeView `json:"universes"`
	// Repos are the multiverse's repositories, sorted: a repository's place in
	// it is its gem's colour, the same in every universe.
	Repos    []string `json:"repos,omitempty"`
	Error    string   `json:"error,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

type universeView struct {
	Name        string            `json:"name"`
	Slug        string            `json:"slug"`
	Project     string            `json:"multiverse"`
	Domain      string            `json:"domain"`
	Dir         string            `json:"dir"`
	Running     int               `json:"running"`
	Created     string            `json:"created,omitempty"`
	LastStarted string            `json:"lastStarted,omitempty"`
	Note        string            `json:"note,omitempty"`
	PR          string            `json:"pr,omitempty"`
	Branches    map[string]string `json:"branches,omitempty"`
	// Behind is the commits its checkouts lack of the branches they follow,
	// summed; `sync` brings them forward.
	Behind    int            `json:"behind,omitempty"`
	Apps      []appView      `json:"apps"`
	Checkouts []checkoutView `json:"checkouts"`
}

type appView struct {
	Key      string        `json:"key"`
	Repo     string        `json:"repo"`
	Branch   string        `json:"branch,omitempty"`
	Path     string        `json:"path"`
	Running  int           `json:"running"`
	Expected int           `json:"expected"`
	OnDemand bool          `json:"onDemand,omitempty"`
	URLs     []urlView     `json:"urls,omitempty"`
	Services []serviceView `json:"services,omitempty"`
}

type urlView struct {
	Host    string `json:"host"`
	Service string `json:"service"`
	URL     string `json:"url"`
	// Forwarded: a host port, not a name behind the proxy.
	Forwarded bool `json:"forwarded,omitempty"`
}

type serviceView struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
	Published string `json:"published,omitempty"`
}

type checkoutView struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch,omitempty"`
	Path   string `json:"path"`
	App    string `json:"app,omitempty"`
	// Against the branch it follows, as last fetched.
	Follows string `json:"follows,omitempty"`
	Behind  int    `json:"behind,omitempty"`
	Ahead   int    `json:"ahead,omitempty"`
	Dirty   bool   `json:"dirty,omitempty"`
}

// codeView is a universe's repositories as the page draws them: one row each,
// and the failures of the hosting services kept apart from the rows so a
// branch with no review is never confused with one nobody could ask about.
type codeView struct {
	Rows []codeRow `json:"rows"`
	// Fetched is when the oldest of the clones last asked its remote: how old
	// what is measured against a remote can be.
	Fetched string `json:"fetched,omitempty"`
}

type codeRow struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch,omitempty"`
	// Path is the checkout's folder, which a file's full path starts with.
	Path string `json:"path,omitempty"`
	// Follows is the branch of origin this one is measured against.
	Follows string    `json:"follows,omitempty"`
	Behind  int       `json:"behind,omitempty"`
	Ahead   int       `json:"ahead,omitempty"`
	Dirty   bool      `json:"dirty,omitempty"`
	Work    *diffView `json:"work,omitempty"`
	// Base is the branch the change is measured against and Change what the
	// branch amounts to against it.
	Base        string `json:"base,omitempty"`
	BaseUnknown bool   `json:"baseUnknown,omitempty"`
	// Landed says Base holds the change already, so it is the record of what
	// landed rather than work still to be reviewed.
	Landed      bool        `json:"landed,omitempty"`
	Change      *diffView   `json:"change,omitempty"`
	Uncommitted *diffView   `json:"uncommitted,omitempty"`
	Review      *reviewView `json:"review,omitempty"`
	ReviewError string      `json:"reviewError,omitempty"`
}

type diffView struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

// reviewView carries Mark, the character the service writes a review's number
// with, so the page draws #12 for GitHub and !12 for GitLab without knowing
// which service anything is on.
type reviewView struct {
	Number int    `json:"number"`
	Mark   string `json:"mark"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	// State is open, draft, merged or closed.
	State   string `json:"state"`
	Author  string `json:"author,omitempty"`
	Updated string `json:"updated,omitempty"`
}

// diffFilesView is the files of one change; patchView is one file's diff.
// configView is the manifest a universe uses, with the one it was last started with
// beside it, and what is wrong with either: for the page to show and compare.
type configView struct {
	// Path is the manifest file; From and Source say where it came from.
	Path   string `json:"path"`
	From   string `json:"from,omitempty"`
	Source string `json:"source,omitempty"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
	YAML   string `json:"yaml"`
	// Problems are what loading it would complain of, all of them.
	Problems []string `json:"problems"`
	// StartedWith is absent for a universe not started since this was kept.
	StartedWith      *configRecordView `json:"startedWith,omitempty"`
	Snapshot         string            `json:"snapshot,omitempty"`
	SnapshotProblems []string          `json:"snapshotProblems,omitempty"`
	Changed          bool              `json:"changed"`
}

type configRecordView struct {
	SHA256  string `json:"sha256"`
	At      string `json:"at"`
	Version string `json:"version,omitempty"`
}

type diffFilesView struct {
	Base  string     `json:"base,omitempty"`
	Files []fileView `json:"files"`
	// Commits are the branch's own, newest first; only for the branch scope.
	Commits []commitView `json:"commits,omitempty"`
}

type commitView struct {
	SHA     string `json:"sha"`
	Author  string `json:"author,omitempty"`
	At      string `json:"at,omitempty"`
	Subject string `json:"subject"`
	Body    string `json:"body,omitempty"`
}

type fileView struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary,omitempty"`
}

type patchView struct {
	Path      string `json:"path"`
	Patch     string `json:"patch"`
	Truncated bool   `json:"truncated,omitempty"`
}

// fileContentView is a file of a checkout as it stands now, for the viewer's raw
// and rendered modes. Text is empty for a binary file.
type fileContentView struct {
	Path      string `json:"path"`
	Text      string `json:"text"`
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Bytes     int64  `json:"bytes"`
	// SHA256 names the version read, which a save sends back.
	SHA256 string `json:"sha256,omitempty"`
}

type multiverseView struct {
	Name string `json:"name"`
	Root string `json:"root"`
	// Where its pieces are, so nobody has to go looking: the definition file, where
	// it was installed from and the folder of the universes.
	Manifest     string            `json:"manifest,omitempty"`
	From         string            `json:"from,omitempty"`
	Source       string            `json:"source,omitempty"`
	UniversesDir string            `json:"universesDir,omitempty"`
	Domain       string            `json:"domain"`
	Expose       string            `json:"expose"`
	Network      string            `json:"network"`
	Proxy        map[string]int    `json:"entrypoints"`
	Repos        []repoView        `json:"repos"`
	Apps         []appDefView      `json:"apps"`
	Env          map[string]string `json:"env,omitempty"`
}

type repoView struct {
	Key string `json:"key"`
	// Clone is the shared clone's path: where secrets go and every universe branches from.
	Clone  string   `json:"clone,omitempty"`
	Loc    *locView `json:"loc,omitempty"`
	URL    string   `json:"url"`
	Dir    string   `json:"dir"`
	Cloned bool     `json:"cloned"`
	// How the clone stands against origin's default branch, as last fetched.
	Follows string `json:"follows,omitempty"`
	Behind  int    `json:"behind,omitempty"`
	Ahead   int    `json:"ahead,omitempty"`
	Dirty   bool   `json:"dirty,omitempty"`
}

type appDefView struct {
	Key      string        `json:"key"`
	Repo     string        `json:"repo"`
	Services []string      `json:"services,omitempty"`
	Optional []string      `json:"optional,omitempty"`
	Hosts    []hostDefView `json:"hosts,omitempty"`
}

type hostDefView struct {
	Name        string   `json:"name"`
	Service     string   `json:"service"`
	Port        int      `json:"port"`
	Entrypoint  string   `json:"entrypoint"`
	AlsoMatch   []string `json:"alsoMatch,omitempty"`
	PortForward string   `json:"portForward,omitempty"`
	Scheme      string   `json:"scheme,omitempty"`
	// Discovered says the host comes from the app's compose files, as a universe
	// last resolved them, and not from the manifest.
	Discovered bool `json:"discovered,omitempty"`
}

type doctorView struct {
	Checks []checkView `json:"checks"`
	OK     bool        `json:"ok"`
}

type checkView struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type overviewView struct {
	Version  string           `json:"version"`
	ReadOnly bool             `json:"readOnly,omitempty"`
	Status   app.StatusReport `json:"status"`
	// RootLoc is where the root catalog lives and Sources where each installed
	// multiverse's manifest came from, by multiverse name.
	RootLoc *locView           `json:"rootLoc,omitempty"`
	Sources map[string]locView `json:"sources,omitempty"`
}

func overviewOf(version string, readOnly bool, rep app.StatusReport) overviewView {
	// A machine with nothing installed has no list, and an absent list is `null`
	// on the wire: the page loops over it.
	if rep.Multiverses == nil {
		rep.Multiverses = []app.MultiverseStatus{}
	}
	v := overviewView{Version: version, ReadOnly: readOnly, Status: rep, RootLoc: locOf(domain.Locate(rep.Catalog.Source, "")), Sources: map[string]locView{}}
	for _, w := range rep.Multiverses {
		if l := locOf(domain.Locate(w.RepoURL, w.Ref)); l != nil {
			v.Sources[w.Name] = *l
		}
	}
	return v
}

// updateView is whether a newer release exists than the one this server is: no
// notice means it is current, or is a build from source, or nothing is known.
type updateView struct {
	Notice *app.UpdateNotice `json:"notice,omitempty"`
}

// helloView is the first thing a page is told on the websocket.
type helloView struct {
	Version  string   `json:"version"`
	Commit   string   `json:"commit,omitempty"`
	Date     string   `json:"date,omitempty"`
	ReadOnly bool     `json:"readOnly,omitempty"`
	Ops      []opView `json:"ops"`
}

type versionInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
	// URL is the release this build is, when it is one: a build from source has none.
	URL string `json:"url,omitempty"`
}

// systemView is what this machine runs on: this server, the command line beside
// it, the tools they drive, and whether a newer release exists.
type systemView struct {
	Server versionInfo   `json:"server"`
	Tools  []toolVersion `json:"tools"`
	Latest latestView    `json:"latest"`
	Format string        `json:"format"`
	// Links are where the project lives: its repository, its releases and its issues.
	Links    systemLinks `json:"links"`
	Listen   string      `json:"listen,omitempty"`
	Started  string      `json:"started,omitempty"`
	ReadOnly bool        `json:"readOnly,omitempty"`
}

type systemLinks struct {
	Repo     string `json:"repo"`
	Releases string `json:"releases"`
	Issues   string `json:"issues"`
}

type toolVersion struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	Note    string `json:"note,omitempty"` // why it is missing, or what it is for
	OK      bool   `json:"ok"`
}

type latestView struct {
	Version string `json:"version,omitempty"`
	// URL is the release's page, with what it brings.
	URL   string `json:"url,omitempty"`
	Newer bool   `json:"newer,omitempty"`
	Error string `json:"error,omitempty"`
}

// nextView is the number a new universe would take, and why it passed others.
type nextView struct {
	Number  int      `json:"number"`
	Skipped []string `json:"skipped,omitempty"`
}

type branchView struct {
	Name  string   `json:"name"`
	Repos []string `json:"repos"`
}

// containerView is one container of a universe, for the side panel.
type containerView struct {
	App     string `json:"app"`
	Service string `json:"service"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Running bool   `json:"running"`
	Ports   string `json:"ports,omitempty"`
}

// statView is one reading of a container's resource use. CPU and memory are
// percentages; mem and memLimit are bytes, which is what can be added up.
type statView struct {
	Name     string  `json:"name"`
	CPU      float64 `json:"cpu"`
	Memory   float64 `json:"memory"`
	MemUsage string  `json:"memUsage"`
	Mem      float64 `json:"mem,omitempty"`
	MemLimit float64 `json:"memLimit,omitempty"`
	NetIO    string  `json:"netIO"`
	PIDs     int     `json:"pids"`
}

// fleetStatsView is one reading of every running container this machine holds
// for the installed multiverses, flat: the page groups it as it likes.
type fleetStatsView struct {
	At      string           `json:"at"`
	Rows    []fleetStatRow   `json:"rows"`
	Sources []fleetStatError `json:"sources,omitempty"`
}

// fleetStatRow says where the container is before it says what it is using.
type fleetStatRow struct {
	Multiverse string `json:"multiverse"`
	Universe   string `json:"universe"`
	App        string `json:"app"`
	Service    string `json:"service"`
	statView
}

// fleetStatError is a multiverse whose reading failed, so the page can say which
// numbers are missing instead of showing a gap.
type fleetStatError struct {
	Multiverse string `json:"multiverse"`
	Error      string `json:"error"`
}

// pulseView is what every universe on the fleet page is using right now, with
// the last minute of CPU and memory as a short series the tile draws. The
// server keeps the series (a ring), so a page that joins gets a full sparkline
// at once rather than one that fills from empty.
type pulseView struct {
	At        string          `json:"at"`
	Universes []pulseUniverse `json:"universes"`
}

type pulseUniverse struct {
	Multiverse string    `json:"multiverse"`
	Universe   string    `json:"universe"`
	CPU        float64   `json:"cpu"`              // cores in use
	CPUCap     float64   `json:"cpuCap"`           // cores it may use
	Mem        float64   `json:"mem"`              // bytes in use
	MemCap     float64   `json:"memCap,omitempty"` // bytes, absent when no limit is set
	Rx         float64   `json:"rx"`               // bytes received since the containers started
	Tx         float64   `json:"tx"`               // bytes sent
	Data       int64     `json:"data,omitempty"`   // volume bytes the universe holds (its own data)
	Src        int64     `json:"src,omitempty"`    // checkout bytes on disk (its worktrees)
	CPUSeries  []float64 `json:"cpuSeries"`
	MemSeries  []float64 `json:"memSeries"`
}

// noteView is one line of a universe's journal, as a page reads it. The time
// is RFC 3339 in UTC, like every other time this server sends.
type noteView struct {
	ID     string   `json:"id"`
	At     string   `json:"at"`
	By     string   `json:"by,omitempty"`
	Text   string   `json:"text"`
	Kind   string   `json:"kind,omitempty"`
	Topics []string `json:"topics,omitempty"`
	From   string   `json:"from,omitempty"`
	Re     string   `json:"re,omitempty"`
}

func noteViewOf(n domain.Note) noteView {
	return noteView{ID: n.ID, At: stamp(n.At), By: n.By, Text: n.Text, Kind: n.Kind, Topics: n.Topics, From: n.From, Re: n.Re}
}

// noteRequest is what a page may ask of a journal: one line added, changed or
// taken out. Who it is by is the page's to say; the id and the time are not.
type noteRequest struct {
	Multiverse string `json:"multiverse"`
	Universe   string `json:"universe"`
	Action     string `json:"action"`
	ID         string `json:"id,omitempty"`
	Text       string `json:"text,omitempty"`
	By         string `json:"by,omitempty"`
}

// commentView is a comment on a universe's code, as a page reads it.
type commentView struct {
	ID         string      `json:"id"`
	At         string      `json:"at"`
	By         string      `json:"by,omitempty"`
	Repo       string      `json:"repo"`
	Path       string      `json:"path"`
	Start      int         `json:"start,omitempty"`
	End        int         `json:"end,omitempty"`
	Side       string      `json:"side,omitempty"`
	Quote      string      `json:"quote,omitempty"`
	Text       string      `json:"text"`
	Replies    []replyView `json:"replies"`
	Resolved   bool        `json:"resolved,omitempty"`
	ResolvedAt string      `json:"resolvedAt,omitempty"`
	ResolvedBy string      `json:"resolvedBy,omitempty"`
}

type replyView struct {
	At   string `json:"at"`
	By   string `json:"by,omitempty"`
	Text string `json:"text"`
}

func commentViewOf(c domain.Comment) commentView {
	v := commentView{ID: c.ID, At: stamp(c.At), By: c.By, Repo: c.Repo, Path: c.Path, Start: c.Start, End: c.End,
		Side: c.Side, Quote: c.Quote, Text: c.Text, Replies: []replyView{}, Resolved: c.Resolved, ResolvedBy: c.ResolvedBy}
	if c.ResolvedAt != nil {
		v.ResolvedAt = stamp(*c.ResolvedAt)
	}
	for _, r := range c.Replies {
		v.Replies = append(v.Replies, replyView{At: stamp(r.At), By: r.By, Text: r.Text})
	}
	return v
}

// commentRequest is what a page may do to the comments: add one, reply to one,
// resolve or reopen one, or take one out.
type commentRequest struct {
	Multiverse string `json:"multiverse"`
	Universe   string `json:"universe"`
	Action     string `json:"action"`
	ID         string `json:"id,omitempty"`
	Repo       string `json:"repo,omitempty"`
	Path       string `json:"path,omitempty"`
	Start      int    `json:"start,omitempty"`
	End        int    `json:"end,omitempty"`
	Side       string `json:"side,omitempty"`
	Quote      string `json:"quote,omitempty"`
	Text       string `json:"text,omitempty"`
	By         string `json:"by,omitempty"`
	// Resolve, on a reply, settles the comment in the same write.
	Resolve bool `json:"resolve,omitempty"`
}

// saveRequest is a file's new text, and the version of it the edit began from.
type saveRequest struct {
	Multiverse string `json:"multiverse"`
	Universe   string `json:"universe"`
	Repo       string `json:"repo"`
	File       string `json:"file"`
	Text       string `json:"text"`
	SHA256     string `json:"sha256"`
}

// agentView is one coding agent the bridge sees working in a universe.
type agentView struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Tool    string `json:"tool,omitempty"`
	State   string `json:"state,omitempty"`
	Dir     string `json:"dir"`
	Focused bool   `json:"focused,omitempty"`
	// Bound says the agent itself said it works here (`multiversectl agents
	// bind`), As what it said it does; otherwise it is here by its folder.
	Bound   bool   `json:"bound,omitempty"`
	As      string `json:"as,omitempty"`
	BoundAt string `json:"boundAt,omitempty"`
	// Via is who sees it: "direct" (its tool's own sessions), "bridge", or
	// both; Delivery when a message reaches it: "now", or "stop" (at its next
	// stop, through its stop hook).
	Via      []string `json:"via,omitempty"`
	Delivery string   `json:"delivery,omitempty"`
	// Queued are the messages waiting for it, oldest first.
	Queued []queuedView `json:"queued,omitempty"`
}

// queuedView is a message waiting for an agent.
type queuedView struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	At   string `json:"at"`
}

// agentsView is a universe's agents.
type agentsView struct {
	Agents []agentView `json:"agents"`
	Error  string      `json:"error,omitempty"`
}

// promptRequest sends a message to one of a universe's agents: the text, and
// with Waiting the comments waiting for an answer.
// Action "unqueue" takes back the queued message Message; "flush" sends the
// agent what is queued for it now.
type promptRequest struct {
	Action     string `json:"action,omitempty"`
	Message    string `json:"message,omitempty"`
	Multiverse string `json:"multiverse"`
	Universe   string `json:"universe"`
	ID         string `json:"id"`
	Text       string `json:"text,omitempty"`
	Waiting    bool   `json:"waiting,omitempty"`
}

// settingsView is the machine's settings the page can change.
type settingsView struct {
	AgentBridge string   `json:"agentBridge"`
	Bridges     []string `json:"bridges"`
}
