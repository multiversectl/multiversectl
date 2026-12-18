// Package app holds the use cases. It depends on the domain and on the ports
// declared here; never on a concrete adapter.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"time"

	"github.com/multiversectl/multiversectl/internal/domain"
)

// RefKind says where a git ref was found.
type RefKind int

const (
	RefNone RefKind = iota
	RefLocal
	RefRemote
)

// Git is the source-control port. Universes are worktrees of one clone, so
// the implementation must keep that clone as the only object store.
type Git interface {
	Clone(ctx context.Context, url, dest string) error
	Fetch(ctx context.Context, repoDir string) error
	// FetchQuietly is Fetch that never asks anybody anything: a remote that wants
	// a password makes it fail. For a page that reads again on its own.
	FetchQuietly(ctx context.Context, repoDir string) error
	AddWorktree(ctx context.Context, repoDir, dest, branch, base string) error
	// RemoveWorktree takes a worktree away. discard says whether to throw away
	// work that is only in it: git refuses otherwise, and whether that refusal
	// is right is a question for the use case, not for this port.
	RemoveWorktree(ctx context.Context, repoDir, dest string, discard bool) error
	// PruneWorktrees makes the clone forget worktrees whose directories are
	// gone, so a directory removed some other way does not keep its branch.
	PruneWorktrees(ctx context.Context, repoDir string) error
	CurrentBranch(ctx context.Context, dir string) (string, error)
	RefExists(ctx context.Context, repoDir, ref string) (RefKind, error)
	// Diverged counts the commits the clone's own branch has that origin's copy,
	// as last fetched, lacks (ahead), and the other way round (behind); onOrigin
	// is false, and the counts nothing, when origin has no such branch.
	Diverged(ctx context.Context, repoDir, branch string) (ahead, behind int, onOrigin bool, err error)
	// CatchUp moves the clone's own branch to origin's copy, as last fetched. It
	// refuses anything but a fast-forward, and a branch checked out anywhere.
	CatchUp(ctx context.Context, repoDir, branch string) error
	// Holds says whether into already has everything ref has: merging ref into
	// it would change nothing, however it got there (a squash merge included).
	Holds(ctx context.Context, repoDir, into, ref string) (bool, error)
	DefaultBranch(ctx context.Context, repoDir string) (string, error)
	// Branches lists a repository's branches by short name: its own, and those
	// origin had when last fetched.
	Branches(ctx context.Context, repoDir string) ([]string, error)
	// CheckedOutAt is the worktree a branch is checked out in, "" when none is.
	// Git allows a branch in one worktree only.
	CheckedOutAt(ctx context.Context, repoDir, branch string) (string, error)
	// AddWorktreeDetached checks ref out without a branch of its own.
	AddWorktreeDetached(ctx context.Context, repoDir, dest, ref string) error
	// DeleteBranchIfSafe removes a local branch only when nothing is lost by it:
	// every commit is already on origin's base branch or on the branch's own
	// remote counterpart. It says whether it did, and why not when it did not.
	DeleteBranchIfSafe(ctx context.Context, repoDir, branch, base string) (deleted bool, why string, err error)
	// Unpushed counts the commits on local branches that are on no remote: work
	// that exists only in this clone.
	Unpushed(ctx context.Context, repoDir string) (int, error)
	// IsTracked says whether git tracks path (relative to dir) in dir's work tree.
	IsTracked(ctx context.Context, dir, path string) (bool, error)
	// ExcludeFile is the absolute path of the exclude file that applies to dir's
	// work tree (`git rev-parse --git-path info/exclude`). It is where a file
	// the tool generates is hidden from git without touching a tracked .gitignore.
	// For a linked worktree git keeps it with the main clone, so it is shared.
	ExcludeFile(ctx context.Context, dir string) (string, error)
	// LsRemote asks a remote for its refs and nothing else, without ever asking
	// anybody a question (no password prompt, no host key prompt): whether a
	// clone of url would work from here. The error carries git's own words.
	LsRemote(ctx context.Context, url string) error
	// Checkout detaches HEAD at ref, a branch (as of origin), tag or commit.
	Checkout(ctx context.Context, repoDir, ref string) error

	// The rest is what writing into a catalog repository needs.
	Init(ctx context.Context, dir string) error
	// Toplevel fails when dir is not inside a work tree.
	Toplevel(ctx context.Context, dir string) (string, error)
	IsClean(ctx context.Context, dir string) (bool, error)
	HasRemote(ctx context.Context, dir string) bool
	// RemoteURL is where origin points, which is how a local checkout is
	// named in a catalog other people read.
	RemoteURL(ctx context.Context, dir string) (string, error)
	// Commit records only paths, so unrelated changes in a user's own
	// repository are never swept into it.
	Commit(ctx context.Context, dir, message string, paths ...string) error
	// AddRemote points a new repository's origin at url.
	AddRemote(ctx context.Context, dir, name, url string) error
	// Push sends HEAD to the named branch of origin.
	Push(ctx context.Context, dir, branch string) error
	// Behind counts the commits origin has, as last fetched, that dir's HEAD
	// lacks; ref is a branch, empty for the default one.
	Behind(ctx context.Context, dir, ref string) (int, error)
	// Ahead counts the commits dir's HEAD has that origin, as last fetched, lacks;
	// ref is a branch, empty for the default one.
	Ahead(ctx context.Context, dir, ref string) (int, error)
	// LastFetch is when dir last fetched from origin, the zero time if never.
	LastFetch(ctx context.Context, dir string) time.Time
	// FastForward moves dir's branch to origin's, and refuses anything else.
	FastForward(ctx context.Context, dir, branch string) error
	// Merge brings origin's branch into dir's HEAD with a merge commit. A merge
	// that conflicts is abandoned, leaving dir as it was.
	Merge(ctx context.Context, dir, branch string) error
	// DiffStat measures how much has changed. With a ref it is the work on
	// dir's HEAD that origin's branch lacks, counted from where the two
	// parted; with none it is what is edited in dir and not committed.
	DiffStat(ctx context.Context, dir, ref string) (DiffStat, error)
	// DiffFiles lists what DiffStat counts, file by file, for the same ref.
	DiffFiles(ctx context.Context, dir, ref string) ([]FileChange, error)
	// Landed says whether origin's ref already holds what is on dir's HEAD:
	// the two differ in nothing, so there is nothing left to merge, however it
	// got there. DiffStat counts from where the branch and the ref parted,
	// which a squash merge leaves untouched — it keeps none of the branch's
	// commits — so that count alone cannot tell landed work from outstanding
	// work. An error is no answer either way, not an answer of "no".
	Landed(ctx context.Context, dir, ref string) (bool, error)
	// DiffPatch is the unified diff of one of those files, cut at limit bytes;
	// truncated says it was.
	DiffPatch(ctx context.Context, dir, ref, path string, limit int) (patch string, truncated bool, err error)
	// Commits are the commits on dir's HEAD that origin's ref lacks, newest
	// first and at most limit of them: what the branch says it did, in the
	// words of whoever did it.
	Commits(ctx context.Context, dir, ref string, limit int) ([]Commit, error)
}

// Commit is one commit of a branch, as its log tells it.
type Commit struct {
	SHA     string
	Author  string
	At      time.Time
	Subject string
	// Body is the message under the subject, empty when there is none.
	Body string
}

// FileChange is one file of a diff.
type FileChange struct {
	Path string
	// OldPath is where a renamed file came from.
	OldPath string
	// Status is added, modified, deleted, renamed or untracked.
	Status  string
	Added   int
	Removed int
	// Binary files change without lines to count.
	Binary bool
}

// DiffStat is a change measured in files and lines, as `git diff --stat` says
// it: what a branch amounts to, where Ahead only says how many commits.
type DiffStat struct {
	Files   int
	Added   int
	Removed int
}

// Empty says nothing changed.
func (d DiffStat) Empty() bool { return d.Files == 0 && d.Added == 0 && d.Removed == 0 }

// RuntimeRequest is one invocation of the container runtime.
type RuntimeRequest struct {
	Project  string
	Files    []string
	Profiles []string
	Services []string
	Env      map[string]string
	WorkDir  string
	// ExecEnv is set inside the process an exec starts, unlike Env, which only
	// compose reads. What a hook running in a service is told about the universe.
	ExecEnv map[string]string
}

// Container is a running unit as the runtime reports it.
type Container struct {
	Name    string
	Service string // the compose service it was started from
	Status  string
	Project string
	Ports   string // every port the runtime reports, exposed ones included
	// Published is only the host port mappings: the ones that would collide
	// with another universe.
	Published string
	// WorkingDir and ConfigFile are where the runtime says the compose project
	// was started from: the first of its compose files, and the directory it
	// ran in. They say whose a project is when its name alone cannot.
	WorkingDir string
	ConfigFile string
}

// ServiceHealth is one container of a compose project as `compose ps` reports
// it. Health is empty for a service with no healthcheck.
type ServiceHealth struct {
	Service string
	State   string // running, exited, restarting, ...
	Health  string // healthy, unhealthy, starting, or ""
}

// ContainerStats is one reading of a container's resource use, as the runtime
// reports it: CPU and Memory are percentages, MemUsage is "used / limit", and
// MemBytes and MemLimit are that pair in bytes, so it can be totalled and
// plotted rather than only printed.
type ContainerStats struct {
	Name     string
	CPU      float64
	Memory   float64
	MemUsage string
	MemBytes float64
	MemLimit float64
	NetIO    string
	// RxBytes and TxBytes are NetIO read as bytes: what the container has
	// received and sent since it started, so a page can total and rate it.
	RxBytes float64
	TxBytes float64
	PIDs    int
}

// Caps is one container's resource limits as the runtime enforces them. A zero
// field is no limit set: the container may use the whole machine.
type Caps struct {
	CPUs float64 // cores
	Mem  int64   // bytes
}

// HostCapacity is the machine the runtime runs on: the denominator for a
// universe that sets no limit of its own.
type HostCapacity struct {
	Cores int
	Mem   int64
}

// Volume is one named volume the runtime holds for a multiverse. A universe's
// data lives in volumes named after its multiverse, which is what a wide listing
// shows to prove two universes share nothing.
type Volume struct {
	Name    string
	Project string
	Driver  string
}

// Runtime is the container port.
type Runtime interface {
	Build(ctx context.Context, r RuntimeRequest) error
	Up(ctx context.Context, r RuntimeRequest) error
	Down(ctx context.Context, r RuntimeRequest, removeVolumes bool) error
	Run(ctx context.Context, r RuntimeRequest, service string, args []string) error
	// Exec runs a command inside an already running container, which is what a
	// database shell or a log tail wants; Run would start a fresh one.
	Exec(ctx context.Context, r RuntimeRequest, service string, args []string) error
	// ExecQuiet is Exec for what the tool runs on its own: no terminal, no input,
	// and what it printed comes back instead of going to the screen, so a try that
	// fails and is made again says nothing until the last one.
	ExecQuiet(ctx context.Context, r RuntimeRequest, service string, args []string) (output string, err error)
	// RemoveAsRoot removes a directory whose files a container left behind as
	// root, which its owner cannot delete: a throwaway container, which can,
	// does it. It is what `universe rm` falls back on instead of telling a person
	// to use sudo.
	RemoveAsRoot(ctx context.Context, dir string) error
	// Restart restarts one service in place, reporting to the runtime's output.
	Restart(ctx context.Context, r RuntimeRequest, service string) error
	// Logs writes the last tail lines of one container to w, and with follow
	// keeps writing as it logs until ctx ends. Both streams arrive on w.
	Logs(ctx context.Context, container string, tail int, follow bool, w io.Writer) error
	// Stats takes one reading of the named containers' resource use.
	Stats(ctx context.Context, containers []string) ([]ContainerStats, error)
	// ContainerCaps reports each named container's resource limits, by container
	// name, as the runtime enforces them; a zero Caps field is no limit set.
	ContainerCaps(ctx context.Context, containers []string) (map[string]Caps, error)
	// HostCapacity is the machine's cores and memory: the denominator for use
	// that has no limit of its own.
	HostCapacity(ctx context.Context) (HostCapacity, error)
	// VolumeSizes is the bytes each named volume holds, for volumes whose name
	// starts with the prefix. It is a slow reading — the runtime walks each
	// volume — so a caller takes it rarely and keeps the answer.
	VolumeSizes(ctx context.Context, namePrefix string) (map[string]int64, error)
	// Inspect reports the merged configuration of the given files: the
	// services defined for the active profiles, their labels and whether they
	// build an image. It is what lets a compose file describe itself instead
	// of a manifest repeating it.
	Inspect(ctx context.Context, r RuntimeRequest) (ProjectConfig, error)
	Containers(ctx context.Context, namePrefix string) ([]Container, error)
	// Health reports, for the project's containers, the state of each and its
	// healthcheck's verdict: what `up` waits on.
	Health(ctx context.Context, r RuntimeRequest) ([]ServiceHealth, error)
	// Volumes reports the named volumes whose name starts with the prefix,
	// each tagged with the multiverse that owns it.
	Volumes(ctx context.Context, namePrefix string) ([]Volume, error)
	Version(ctx context.Context) (string, error)
}

// ProjectConfig is the merged view of an app's compose files.
type ProjectConfig struct {
	Services map[string]ServiceConfig
}

// ServiceConfig is one service as the runtime understands it.
type ServiceConfig struct {
	// NetworkMode is the service's network_mode ("host", "service:db", ...),
	// which compose refuses to combine with a list of networks.
	NetworkMode string
	Labels      map[string]string
	Build       bool
	Ports       []int // container ports it exposes or publishes
	// Networks are the networks docker puts the service on, by the names it
	// gives them, the project's default network first: the proxy reaches the
	// service on the first of them. A compose file may name its own networks,
	// and then there is no <project>_default network at all.
	Networks []string
}

// Names returns the service names, sorted.
func (p ProjectConfig) Names() []string {
	out := make([]string, 0, len(p.Services))
	for name := range p.Services {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ProxyRequest is the shared ingress every universe is reached through.
type ProxyRequest struct {
	Domain  string
	Network string
	// Listeners are every port it listens on, each published on an address of
	// its own: the loopback address is what keeps universes off the network, and
	// it is not the hostnames' job. They are the union of what the multiverses it
	// serves ask for, so one that stays local and one that is open to the network
	// are served at once.
	Listeners []domain.Listener
	// Certificates are what the TLS listeners present.
	Certificates []domain.Certificate
}

// ProxyStatus is what Doctor reports about the ingress.
type ProxyStatus struct {
	Running   bool
	Listeners []domain.Listener
	// Certificates are the certificates it presents, as files on this machine.
	Certificates []domain.Certificate
}

// Entrypoints are the listeners' ports by name.
func (p ProxyStatus) Entrypoints() map[string]int {
	out := make(map[string]int, len(p.Listeners))
	for _, l := range p.Listeners {
		out[l.Name] = l.Port
	}
	return out
}

// Proxy is the ingress port.
type Proxy interface {
	EnsureNetwork(ctx context.Context, name string) error
	// ConnectNetwork joins the running proxy to a network an app's routed services
	// are on, and DisconnectProject leaves every network of an app's compose
	// project again, which has to happen before the app is taken down: compose
	// cannot remove a network the proxy is still on. Neither restarts the proxy.
	ConnectNetwork(ctx context.Context, name string) error
	DisconnectProject(ctx context.Context, project string) error
	EnsureUp(ctx context.Context, r ProxyRequest) error
	Down(ctx context.Context) error
	Status(ctx context.Context) (ProxyStatus, error)
	// Serving names the running containers that are labelled as served by this
	// proxy, whichever multiverse or user on the machine started them. It asks the
	// container runtime, not a manifest, so it knows of what no manifest can be
	// read for.
	Serving(ctx context.Context) ([]string, error)
}

// Route is one hostname the proxy must send to one service port.
type Route struct {
	Name string // unique per universe, e.g. "app-u3"
	// Router is what the proxy calls the route: unique on the machine, since the
	// proxy sees the containers of every multiverse and two with a host of the
	// same name in the same universe would be one router defined twice, which it
	// answers for neither. Empty means Name.
	Router     string
	Hostname   string
	Aliases    []string // further hostnames routed to the same service
	Service    string
	Port       int
	Entrypoint string
	Project    string
	Network    string
	// HostPort, when set, is the host port the service is also published on
	// (bound to OverrideRequest.Bind). ForwardURL is the address that gives.
	HostPort   int
	ForwardURL string
	// ByIP says ForwardURL is the host's only address: no name is shown for it.
	ByIP bool
	// Scheme is how the proxy talks to the service; empty is plain http.
	Scheme string
	// Ready and Probe are the host's settings of the same names.
	Ready string
	Probe string
}

// Router materialises routing for a universe's apps. Returning extra runtime
// files lets an implementation express routes in the runtime's own terms
// (labels) instead of a side channel the runtime cannot see.
type Router interface {
	Materialize(ctx context.Context, r OverrideRequest) (extraFiles []string, err error)
}

// OverrideRequest is everything the generated compose fragment carries for one
// app of one universe: where it answers, which services must give up their
// host ports, and the values only this universe knows.
type OverrideRequest struct {
	Dir       string
	App       string
	Routes    []Route
	Unpublish []string
	Env       []ServiceEnv
	// Bind is the address forwarded host ports are published on.
	Bind string
}

// ServiceEnv is the environment one service asked for with labels.
type ServiceEnv struct {
	Service string
	Vars    []EnvVar
}

// EnvVar is one variable written into the generated fragment.
type EnvVar struct {
	Name  string
	Value string
}

// Files is the filesystem port.
type Files interface {
	Exists(path string) bool
	MkdirAll(path string) error
	CopyFile(src, dst string) error
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, perm fs.FileMode) error
	RemoveAll(path string) error
	Symlink(target, link string) error
	ListDirs(path string) ([]string, error)
	// ListFiles names the regular files directly in a directory.
	ListFiles(path string) ([]string, error)
	Rename(oldPath, newPath string) error
	Chmod(path string, perm fs.FileMode) error
	TempFile(pattern string) (string, error)
	// Mode is the type and permission of path without following a link, so a
	// symlink is told from the file it points at. It fails when path is absent.
	Mode(path string) (fs.FileMode, error)
	// RealPath is path with every symlink resolved.
	RealPath(path string) (string, error)
	// Size is the bytes a file or directory takes, links not followed.
	Size(path string) (int64, error)
}

// Answer is what an address said to a probe: the HTTP status, and the start of
// the body, which is what tells the proxy's own error from the service's.
type Answer struct {
	Status int
	Body   string
}

// System is the host port: identity, network facts and tool lookup.
type System interface {
	UID() int
	GID() int
	Getenv(key string) string
	// ProcessEnv is a variable as this process has it, and so as the programs
	// it starts (docker compose) see it: Getenv is the user's directories as
	// multiversectl uses them, relocated under a state directory.
	ProcessEnv(key string) string
	LANIP(ctx context.Context) (string, error)
	Resolve(ctx context.Context, host string) ([]string, error)
	PortFree(ctx context.Context, port int) (bool, error)
	// FreePort asks the kernel for a port nothing is listening on.
	FreePort(ctx context.Context) (int, error)
	// Probe asks url once and returns what it answered, without following
	// redirects: any answer means something is listening.
	Probe(ctx context.Context, url string) (Answer, error)
	// Dial opens a TCP connection to host:port and closes it: whether anything
	// is listening there.
	Dial(ctx context.Context, address string) error
	// FreeSpace is how many bytes are free for a user on the filesystem path is on.
	FreeSpace(ctx context.Context, path string) (uint64, error)
	Which(name string) (string, bool)
}

// HostCommand is a command a hook runs on this machine.
type HostCommand struct {
	Args []string
	Dir  string
	// Env is added to this process's own environment.
	Env map[string]string
}

// Commands runs what a hook asks to run on the machine, with no shell and no
// terminal. What it printed comes back, with the error, so a try that fails and
// is made again says nothing until the last one.
type Commands interface {
	RunHost(ctx context.Context, c HostCommand) (output string, err error)
}

// Release is one published build of this tool.
type Release struct {
	Version string
	Assets  map[string]string // asset name -> download URL
	// Fixes are the bug fixes its changelog lists, and Changes how many other
	// entries it has: features, breaking changes.
	Fixes   []string
	Changes int
	// Pending is a newer version that is published but whose binaries are not
	// all attached yet. Only the newest finished release carries it, and only
	// when such a version exists.
	Pending string
}

// Releases is the self-update port.
type Releases interface {
	Latest(ctx context.Context) (Release, error)
	// Recent is the newest finished releases, newest first: enough of them to
	// say what a build that is a few versions behind has missed.
	Recent(ctx context.Context) ([]Release, error)
	// Download writes the URL to dest and returns the SHA-256 of what it
	// wrote, in lower-case hex. The digest is taken from the bytes as they
	// land, so it describes the file that is there and not a second read of
	// something that may have changed.
	Download(ctx context.Context, url, dest string) (sum string, err error)
}

// UpdateStore keeps what the last look for a newer release found, where the
// command line and the web view, which are separate processes, both find it.
type UpdateStore interface {
	// Load reads it; false when nothing was ever kept or it cannot be read.
	Load() (UpdateRecord, bool)
	Save(UpdateRecord) error
}

// Origin is where a multiverse's manifest came from. It is recorded at install
// so update and status can tell when the manifest or the catalog has moved on.
type Origin struct {
	Repo string `yaml:"repo,omitempty"`
	Ref  string `yaml:"ref,omitempty"`
	Path string `yaml:"path,omitempty"`
}

// MultiverseEntry is one multiverse this machine knows how to reach.
type MultiverseEntry struct {
	Root     string `yaml:"root"`
	Manifest string `yaml:"manifest"`

	// From is the catalog path it was installed from, empty when it was
	// installed from a repository or file directly.
	From   string `yaml:"from,omitempty"`
	Source Origin `yaml:"source,omitempty"`

	// Order is how the person put its apps, and the services of each, in the
	// web view; every universe of the multiverse is shown in it.
	Order *AppOrder `yaml:"order,omitempty"`
}

// AppOrder is an order chosen for a multiverse's apps and the services inside
// each. What it does not name keeps its own place, after what it does.
type AppOrder struct {
	Apps     []string            `yaml:"apps,omitempty" json:"apps"`
	Services map[string][]string `yaml:"services,omitempty" json:"services"`
}

// Config is where this machine keeps what it knows: the catalog it points at
// and the multiverses it has started from. Several can coexist; which one a
// command acts on is told by -m, by the folder it is run in, or by there being
// only one — nothing is remembered as "the current one".
type Config struct {
	Multiverses map[string]MultiverseEntry `yaml:"multiverses,omitempty"`

	// Catalog is where this machine's catalog lives: a git URL or a local
	// file. Empty until one is chosen.
	Catalog string `yaml:"catalog,omitempty"`

	// Ignored is the paths of catalog nodes this machine leaves out (see
	// domain.Node.Ignored), as they are written in the tree: "backend/billing".
	Ignored []string `yaml:"ignored,omitempty"`

	// AgentBridge is the program that reaches the coding agents running on
	// this machine (see AgentBridge), "" for none. Only a program named
	// multiversectl-* is taken: it is run by the web view on request.
	AgentBridge string `yaml:"agentBridge,omitempty"`

	// SkipHerdrUpdate leaves the herdr integration as it is when multiversectl
	// updates itself: the user installed it, and may want to keep its release.
	SkipHerdrUpdate bool `yaml:"skipHerdrUpdate,omitempty"`
}

// ConfigStore persists Config for the current user.
type ConfigStore interface {
	Load() (Config, error)
	Save(c Config) error
	Path() string
}

// ErrNotInteractive is what a Prompter returns when input is not a terminal:
// the caller should have been given the answer as a flag.
var ErrNotInteractive = errors.New("an answer is needed but input is not a terminal; pass it as a flag")

// Prompter asks the user a question. Every use case that prompts also takes the
// answer as a flag, so scripts never reach it.
type Prompter interface {
	Select(label string, options []Option, def int) (int, error)
	// MultiSelect returns no indexes when the user presses Enter alone: that
	// is how they back out.
	MultiSelect(label string, options []Option) ([]int, error)
	Confirm(label string, def bool) (bool, error)
	Input(label, def string) (string, error)
}

// Option is one line of a menu. A Disabled one is shown, with its Note saying
// why, but cannot be chosen: hiding it would leave the user wondering where it
// went.
type Option struct {
	Label    string
	Note     string
	Disabled bool
	// Checked starts a MultiSelect with the line ticked.
	Checked bool
}

// HostAt is a RepoHost that can also be a self-hosted instance of its service.
type HostAt interface {
	At(hostname string) RepoHost
}

// RepoHost creates repositories on a hosting service.
type RepoHost interface {
	// Name is the service's own name, such as GitHub.
	Name() string
	// Available says why the service cannot be used, nil when it can. A
	// *HostUnavailable says whether signing in would fix it.
	Available(ctx context.Context) error
	// Create makes a repository; name is owner/name, or just a name for the
	// signed-in account's own.
	Create(ctx context.Context, name string, private bool) (url string, err error)
	// Login signs in, handing the terminal to the service's own tool, which
	// opens a browser or shows a code. It returns when that is done.
	Login(ctx context.Context) error
	// Accounts are the places a repository can be made or listed: the signed-in
	// user first, then the organizations or groups they belong to.
	Accounts(ctx context.Context) ([]Account, error)
	// Repos lists an account's repositories, for searching through them.
	Repos(ctx context.Context, account string) ([]RemoteRepo, error)
	// ReposWithTopic finds, across every account the user can see, the
	// repositories carrying a topic. It is how a new machine finds a root.
	ReposWithTopic(ctx context.Context, topic string) ([]RemoteRepo, error)
	// AddTopic puts a topic on a repository, named by its URL.
	AddTopic(ctx context.Context, repoURL, topic string) error
	// Owns says whether a repository URL is on this service.
	Owns(repoURL string) bool
	// FindReview is the pull or merge request whose source is branch: the open
	// one when there is one, otherwise the latest that was merged or closed; nil
	// when there never was one. It only reads: it opens nothing and signs nobody
	// in, and a service that cannot be reached is an error, not an absence.
	FindReview(ctx context.Context, repoURL, branch string) (*Review, error)
}

// Review is a pull request on GitHub or a merge request on GitLab: the one
// thing about a universe's branch that is neither in the checkout nor in the
// clone, and the thing people most want to know about it.
type Review struct {
	// Number is as the service counts them, drawn as #12 or !12.
	Number int
	Title  string
	URL    string
	// State is open, draft (open, and not asking to be merged yet), merged or
	// closed.
	State string
	// Base is the branch it asks to be merged into.
	Base string
	// Author is who opened it, Updated when it last moved.
	Author  string
	Updated time.Time
}

// ReviewMerged is the one review state anything here decides by: the service
// has merged it, so the work is in the base branch whatever the branch still
// looks like.
const ReviewMerged = "merged"

// Account is a user, organization or group on a hosting service.
type Account struct {
	Name string
	Org  bool
}

// RemoteRepo is a repository on a hosting service.
type RemoteRepo struct {
	Name        string // owner/name
	URL         string
	Description string
	Private     bool
}

// ProjectDraft is what a new multiverse's manifest is written from.
type ProjectDraft struct {
	Name  string
	Repos []DraftRepo
}

// DraftRepo is one repository of the multiverse; Dir is where it sits under the
// multiverse root. A repository runs from its own compose file when it has one.
type DraftRepo struct {
	Key, URL, Dir string
}

// ManifestWriter turns a draft into a multiverse.yaml.
type ManifestWriter interface {
	Multiverse(d ProjectDraft) ([]byte, error)
	// Agents is a short AGENTS.md for the multiverse's repository: what it is and
	// how to work with it and with the tool. source is how someone installs
	// the multiverse, the repository's URL or, before it has one, a path.
	Agents(d ProjectDraft, source string) ([]byte, error)
}

// CatalogEditor changes catalog files while keeping the comments and layout
// a person wrote, which a decode and re-encode of the domain model would lose.
type CatalogEditor interface {
	Scaffold(name string) []byte
	AddCatalogRef(data []byte, ref domain.CatalogRef) ([]byte, error)
	AddMultiverseRef(data []byte, ref domain.MultiverseRef) ([]byte, error)
	RemoveRef(data []byte, name string) ([]byte, error)
	// MultiverseName reads metadata.name from a multiverse.yaml.
	MultiverseName(data []byte) (string, error)
	// MultiverseRoot reads spec.root, which is a path on one machine.
	MultiverseRoot(data []byte) string
}

// ManifestLoader reads a multiverse manifest from disk, so a use case can look
// at multiverses other than the one it was built for.
type ManifestLoader interface {
	Load(path string) (*domain.Manifest, error)
	// Decode reads manifest text that is not (or no longer) in a file, with dir
	// the folder its relative paths are against: what a universe was started with.
	Decode(data []byte, dir string) (*domain.Manifest, error)
}

// PartLoader is what a ManifestLoader may also do: read a multiverse together
// with the files its repositories carry for themselves, taken from the first of
// the directories given for each. It is how a universe reads its own checkout's
// file and not the shared clone's. A loader without it leaves every universe on
// the clone.
type PartLoader interface {
	LoadMerged(path string, dirs func(repoKey string) []string) (*domain.Manifest, error)
}

// CatalogDecoder turns a catalog file into the domain model; the app stays
// ignorant of the file format.
type CatalogDecoder interface {
	Decode(data []byte) (*domain.Catalog, error)
}

// Store persists universe state.
type Store interface {
	Save(st domain.UniverseState) error
	Load(id string) (domain.UniverseState, error)
	List() ([]domain.UniverseState, error)
	Delete(id string) error
	// SaveConfig keeps the text of the manifest a universe was started with, beside
	// its state; LoadConfig reads it back, and says domain.ErrNotFound when none
	// was kept (a universe started before it was).
	SaveConfig(id string, data []byte) error
	LoadConfig(id string) ([]byte, error)
	// Notes is a universe's journal, in the order it was written; a universe
	// that has none is no error. CreateNote writes a note that is not there
	// yet and says domain.ErrExists when that id is taken, so two writers that
	// pick the same id cannot write over one another. SaveNote writes over one
	// note, which is how a line is changed or taken out, and leaves every other
	// note alone.
	Notes(id string) ([]domain.Note, error)
	CreateNote(id string, n domain.Note) error
	SaveNote(id string, n domain.Note) error
	// Comments are the remarks left on a universe's code, removed ones
	// included, in the order they were made; Create and Save are as for notes.
	Comments(id string) ([]domain.Comment, error)
	CreateComment(id string, c domain.Comment) error
	SaveComment(id string, c domain.Comment) error
}

// Output is the presentation port; use cases never write to stdout directly.
type Output interface {
	Info(format string, a ...any)
	OK(format string, a ...any)
	Warn(format string, a ...any)
	Plain(format string, a ...any)
	Table(headers []string, rows [][]string)
}

// ServerProcess runs the web view as a background process of its own. The web
// view is a separate program (multiversectl-server); this is how the command
// line starts and stops it without containing it.
type ServerProcess interface {
	// Start launches it detached and returns once it answers. A server that is
	// already running is returned as it is, with ErrServerRunning.
	Start(ctx context.Context, o ServerStart) (ServerInfo, error)
	// Stop ends the server this port started, ErrServerNotRunning when none is.
	Stop(ctx context.Context) (ServerInfo, error)
	Status(ctx context.Context) (ServerInfo, error)
	// Restart stops the running server and starts it again with the options it
	// had, so a new build is the one that runs. ErrServerNotRunning when none is.
	Restart(ctx context.Context) (ServerInfo, error)
	// Pair asks the running server for a code that lets another machine in
	// without the link. ErrServerNotRunning when none is.
	Pair(ctx context.Context) (ServerInvite, error)
}

// ServerInvite is a way into the running web view for a machine that cannot be
// handed the link: a short code, said out loud or typed, and where to type it.
type ServerInvite struct {
	Code    string
	Expires time.Time
	// At is where another machine on this network would open it, best first.
	// Empty, or loopback only, when the server was not started with --expose.
	At []string
	// Exposed says whether the server answers anywhere but this machine.
	Exposed bool
}

// ServerStart says where the server listens.
type ServerStart struct {
	Addr   string
	Expose bool
	// ReadOnly starts the web view without any action.
	ReadOnly bool
}

// ServerInfo is a running server.
type ServerInfo struct {
	PID     int
	URL     string
	Started time.Time
	Log     string
	// Outdated is when the program on disk was replaced after this one started,
	// so what is running is an older build than what is installed.
	Outdated bool
}

var (
	ErrServerRunning    = errors.New("the server is already running")
	ErrServerNotRunning = errors.New("the server is not running")
)

// HostUnavailable is why a hosting service cannot be used right now. CanSignIn
// says the tool is there and only the person is missing, which Login fixes;
// otherwise something has to be installed first.
type HostUnavailable struct {
	Reason    string
	CanSignIn bool
	// Fix is the command that signs in, when that is what is missing.
	Fix string
}

func (e *HostUnavailable) Error() string { return e.Reason }

// Progress shows that something slow is happening and ends with it, leaving
// nothing behind. Without a terminal it just runs fn.
type Progress interface {
	Do(label string, fn func(ctx context.Context) error) error
	// Parallel runs the jobs, at most limit at a time, drawing one line for each
	// (waiting, running, done, failed). It returns one error per job, in order.
	// A job must not print.
	Parallel(label string, limit int, jobs []Job) []error
}

// Job is one named piece of work for Progress.Parallel.
type Job struct {
	Name string
	Run  func(ctx context.Context) error
}

// Locks keeps two processes out of each other's way: the command line and the
// web view are separate programs acting on the same universes, and nothing in
// one can see what the other is in the middle of.
//
// A lock is released when it is let go, and by the operating system when the
// process that holds it ends, however it ends — there is no stale lock to
// clean up after a kill or a crash.
type Locks interface {
	// Acquire takes the lock that path names, waiting up to wait for whoever
	// holds it. It returns ErrBusy, naming the holder when it can say, rather
	// than waiting forever: somebody watching a command wants to be told that
	// something else is doing the work, not to sit in silence.
	Acquire(ctx context.Context, path string, wait time.Duration) (Unlock, error)
}

// Unlock releases a lock. It is safe to call more than once.
type Unlock func()

// Busy says something else holds the lock, and who.
type Busy struct {
	What   string // what is being waited for, as a person would say it
	Holder string // the process that has it, when it could be read
	// Waited is how long it was waited for before giving up; 0 when not said.
	Waited time.Duration
}

func (e *Busy) Error() string {
	who := "another multiversectl is working on it"
	if e.Holder != "" {
		who = e.Holder + " is working on it"
	}
	if e.Waited <= 0 {
		return e.What + " is busy: " + who
	}
	return fmt.Sprintf("%s is busy: %s, and was still after %s; try again when it is done, or wait longer with %s=10m",
		e.What, who, e.Waited.Round(time.Second), LockWaitEnv)
}

// AgentBridge reaches the coding agents running in terminals on this machine —
// Claude Code, Codex, OpenCode, whatever the terminal manager behind the bridge
// recognises — so a person can send one a message from the web view. The core
// knows only this contract; the bridge (multiversectl-herdr, for one) is a
// program of its own: `<bridge> agents` prints the agents as a JSON array of
// Agent, and `<bridge> prompt <id>` submits standard input to one as a prompt;
// `<bridge> self` prints the Agent the calling process runs in, and
// `<bridge> read <id>` what its terminal shows lately.
type AgentBridge interface {
	// Program is the bridge configured, "" when there is none.
	Program() string
	Agents(ctx context.Context) ([]Agent, error)
	Prompt(ctx context.Context, id, text string) error
	// Self is the agent this process was started by: how an agent names itself.
	Self(ctx context.Context) (Agent, error)
	// Read is the recent text of the agent's terminal, the last lines lines of it.
	Read(ctx context.Context, id string, lines int) (string, error)
	// Candidates are the programs on PATH that could be the bridge.
	Candidates() []string
}

// Agent is one coding agent the bridge can see.
type Agent struct {
	// ID is the bridge's own handle for it, passed back to Prompt.
	ID string `json:"id"`
	// Name is what the person called it, if anything; Tool what it is
	// ("claude", "codex"); State whether it is working, idle or blocked.
	Name  string `json:"name,omitempty"`
	Tool  string `json:"tool,omitempty"`
	State string `json:"state,omitempty"`
	// Dir is where it runs, which is how a universe finds its own agents.
	Dir string `json:"dir"`
	// Focused is the one the person is looking at.
	Focused bool `json:"focused,omitempty"`
	// Session is the tool's own id for the conversation (Claude Code's
	// session, Codex's thread), when known: how one agent seen by both the
	// bridge and AgentSessions is known to be one.
	Session string `json:"session,omitempty"`
	// Pane is the bridge's id for an agent AgentSessions found too: messages
	// go through the bridge, which types them in at once.
	Pane string `json:"pane,omitempty"`
	// Promptable says its own session takes a message mid-session (Codex's
	// queue); one that does not hears from outside only through a pane, or at
	// its stop hook.
	Promptable bool `json:"promptable,omitempty"`
	// Via says who sees it: "bridge", "direct", or both.
	Via []string `json:"via,omitempty"`
	// Bound is set when the agent said it works in the universe (see
	// BindAgent); the bridge never sets it.
	Bound *Binding `json:"bound,omitempty"`
}

// AgentSessions reaches the coding agents directly, through what each tool
// keeps on the machine — Claude Code's and Codex's sessions and transcripts —
// with no terminal manager in between. Its ids are "<tool>:<session>".
type AgentSessions interface {
	// Agents are the sessions running now.
	Agents(ctx context.Context) ([]Agent, error)
	// Self is the agent this process was started by, read from the
	// environment the tool gives the commands it runs; false when none.
	Self(ctx context.Context) (Agent, bool)
	// Conversation is the agent's conversation, its last limit turns.
	Conversation(ctx context.Context, id string, limit int) ([]Turn, error)
	// Prompt hands a Promptable agent a message now; for one that is not, it
	// is an error (its messages wait in the AgentInbox).
	Prompt(ctx context.Context, id, text string) error
}

// Turn is one step of an agent's conversation: what the person said, what the
// agent answered (markdown), or a tool it used.
type Turn struct {
	// Role is "user", "agent" or "tool".
	Role string `json:"role"`
	Text string `json:"text,omitempty"`
	// Tool is the tool's name, Text then what it was asked, in a few words;
	// Failed says it answered with an error.
	Tool   string `json:"tool,omitempty"`
	Failed bool   `json:"failed,omitempty"`
	// Web says a user turn came from the web view: comments or a message
	// sent from the page, not typed in the terminal.
	Web bool      `json:"web,omitempty"`
	At  time.Time `json:"at,omitempty"`
}

// AgentInbox holds the messages for agents that cannot be reached at once, a
// file each under the universe, until the agent takes them (its stop hook
// does). The state store is one.
type AgentInbox interface {
	QueueMessage(universe string, m Message) error
	// Messages are the agent's messages in the universe, oldest first, left there.
	Messages(universe, agent string) ([]Message, error)
	// TakeMessages returns the agent's messages in the universe and removes them.
	TakeMessages(universe, agent string) ([]Message, error)
	// DropMessage removes one, by its id; none there is no error.
	DropMessage(universe, agent, id string) error
}

// Message is a message waiting for an agent.
type Message struct {
	// ID orders the messages: the time it was queued, in nanoseconds.
	ID    string    `json:"id"`
	Agent string    `json:"agent"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
	// From is the universe a note came from (see NotePrompt); empty for a
	// message the user sent from the web view.
	From string `json:"from,omitempty"`
}

// Binding is an agent's word that it works in a universe: certain where its
// folder is only a guess, since an agent can run anywhere and cd anywhere.
type Binding struct {
	// Agent is the bridge's id for it.
	Agent string `json:"agent"`
	Tool  string `json:"tool,omitempty"`
	// As is what it says it is doing there, if it said.
	As string    `json:"as,omitempty"`
	At time.Time `json:"at"`
}

// BindingStore keeps the bindings of each universe, one file to an agent. The
// state store is one; a Store that is not has no bindings.
type BindingStore interface {
	Bindings(id string) ([]Binding, error)
	SaveBinding(id string, b Binding) error
	DeleteBinding(id, agent string) error
}
