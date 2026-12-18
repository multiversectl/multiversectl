package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// SkillDeps are the ports Skills needs.
type SkillDeps struct {
	Files   Files
	System  System
	Out     Output
	Version string
}

// Skills installs the agent skill that teaches a coding agent to use this tool
// and keeps what it installed in step with the binary, as Completions does for
// a shell. The text belongs to the command line; the use case only places it.
type Skills struct{ SkillDeps }

// NewSkills builds the use case.
func NewSkills(d SkillDeps) *Skills { return &Skills{d} }

// skillName is the folder a skill lives in, and its name.
const skillName = "multiversectl"

// skillMark heads the body of an installed skill. Reading it back is how a
// newer binary knows the file is its own, and how old it is; a file without it
// was written by someone else and is never touched.
var skillMark = regexp.MustCompile(`multiversectl-skill-version: (\S+) -->`)

// SkillAgent is a coding agent that reads skills, and where it reads them.
// Most read the open Agent Skills folder, .agents/skills; Claude Code reads
// its own. Several also read the other's (OpenCode and Devin read both), so
// one copy in each of the two folders reaches all of them.
type SkillAgent struct {
	Name string
	// Dir is the folder of skills it reads, under the home for a user's
	// skills and under a repository for that repository's; Also are the other
	// folders it reads, where a copy reaches it as well.
	Dir  string
	Also []string
	// Homes are folders under the home its presence leaves; Program is its
	// command. Either says it is installed.
	Homes   []string
	Program string
}

// SkillAgents are the agents the skill is written for.
var SkillAgents = []SkillAgent{
	{Name: "claude", Dir: filepath.Join(".claude", "skills"), Homes: []string{".claude"}, Program: "claude"},
	{Name: "codex", Dir: filepath.Join(".agents", "skills"), Homes: []string{".codex"}, Program: "codex"},
	{Name: "devin", Dir: filepath.Join(".agents", "skills"), Also: []string{filepath.Join(".claude", "skills")}, Homes: []string{filepath.Join(".config", "devin")}, Program: "devin"},
	{Name: "opencode", Dir: filepath.Join(".agents", "skills"), Also: []string{filepath.Join(".claude", "skills")}, Homes: []string{filepath.Join(".config", "opencode")}, Program: "opencode"},
}

// SkillAgentNames are the names --agent takes.
func SkillAgentNames() []string {
	out := make([]string, 0, len(SkillAgents))
	for _, a := range SkillAgents {
		out = append(out, a.Name)
	}
	return out
}

// Detected are the agents installed on this machine.
func (s *Skills) Detected() []SkillAgent {
	h, err := s.home()
	if err != nil {
		return nil
	}
	var out []SkillAgent
	for _, a := range SkillAgents {
		found := false
		for _, d := range a.Homes {
			if s.Files.Exists(filepath.Join(h, d)) {
				found = true
			}
		}
		if !found && a.Program != "" {
			_, found = s.System.Which(a.Program)
		}
		if found {
			out = append(out, a)
		}
	}
	return out
}

// Dirs are the folders of skills to write for the agents named ("all" for
// every one), under base: the home when base is empty. With none named, they
// are those of the agents installed here, or of all when none is.
func (s *Skills) Dirs(names []string, base string) ([]string, error) {
	if base == "" {
		h, err := s.home()
		if err != nil {
			return nil, err
		}
		base = h
	}
	var agents []SkillAgent
	switch {
	case len(names) == 0:
		if agents = s.Detected(); len(agents) == 0 {
			agents = SkillAgents
		}
	case slices.Contains(names, "all"):
		agents = SkillAgents
	default:
		for _, n := range names {
			i := slices.IndexFunc(SkillAgents, func(a SkillAgent) bool { return a.Name == strings.ToLower(strings.TrimSpace(n)) })
			if i < 0 {
				return nil, fmt.Errorf("%q is not an agent the skill is written for: %s, or all", n, strings.Join(SkillAgentNames(), ", "))
			}
			agents = append(agents, SkillAgents[i])
		}
	}
	var out []string
	for _, a := range agents {
		if d := filepath.Join(base, a.Dir); !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out, nil
}

// readers are the agents that read the skills of a folder, when it is one of
// the user's own.
func (s *Skills) readers(dir string) []string {
	h, err := s.home()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range SkillAgents {
		for _, d := range append([]string{a.Dir}, a.Also...) {
			if filepath.Join(h, d) == dir {
				out = append(out, a.Name)
				break
			}
		}
	}
	return out
}

// SkillInstall is one place a skill is installed.
type SkillInstall struct {
	// Dir is the folder of skills (such as ~/.claude/skills), File the SKILL.md.
	Dir  string `json:"dir"`
	File string `json:"file"`
	// Agents are the agents that read it, when it is in the home.
	Agents []string `json:"agents,omitempty"`
	// Version is what the file says it is; empty when it is missing or not ours.
	Version string `json:"version,omitempty"`
	Present bool   `json:"present"`
	Ours    bool   `json:"ours"`
}

// Current says the file is ours and written by this version.
func (i SkillInstall) Current(version string) bool { return i.Ours && i.Version == version }

func (s *Skills) home() (string, error) {
	h := s.System.Getenv("HOME")
	if h == "" {
		return "", errors.New("$HOME is not set")
	}
	return h, nil
}

// GlobalDir is where a user-level skill goes for Claude Code.
func (s *Skills) GlobalDir() (string, error) {
	h, err := s.home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".claude", "skills"), nil
}

// installs is the list of places this tool put a skill, so an upgrade finds
// multiverse-level ones too.
func (s *Skills) installsFile() (string, error) {
	h, err := s.home()
	if err != nil {
		return "", err
	}
	conf := s.System.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		conf = filepath.Join(h, ".config")
	}
	return filepath.Join(conf, "multiversectl", "skills.list"), nil
}

func (s *Skills) recorded() []string {
	file, err := s.installsFile()
	if err != nil {
		return nil
	}
	b, err := s.Files.ReadFile(file)
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (s *Skills) record(dirs []string) error {
	file, err := s.installsFile()
	if err != nil {
		return err
	}
	if err := s.Files.MkdirAll(filepath.Dir(file)); err != nil {
		return err
	}
	return s.Files.WriteFile(file, []byte(strings.Join(dirs, "\n")+"\n"), 0o644)
}

func (s *Skills) render(body string) string {
	return strings.ReplaceAll(body, "{{version}}", s.Version)
}

// inspect reads one place.
func (s *Skills) inspect(dir string) SkillInstall {
	i := SkillInstall{Dir: dir, File: filepath.Join(dir, skillName, "SKILL.md"), Agents: s.readers(dir)}
	b, err := s.Files.ReadFile(i.File)
	if err != nil {
		return i
	}
	i.Present = true
	if m := skillMark.FindSubmatch(b); m != nil {
		i.Ours, i.Version = true, string(m[1])
	}
	return i
}

// Install writes the skill under dir. It refuses to replace a skill of that
// name that this tool did not write.
func (s *Skills) Install(dir, body string) error {
	i := s.inspect(dir)
	if i.Present && !i.Ours {
		return fmt.Errorf("%s exists and multiversectl did not write it; move it away, or install somewhere else with --dir", i.File)
	}
	if err := s.write(i, body); err != nil {
		return err
	}
	dirs := s.recorded()
	for _, d := range dirs {
		if d == dir {
			s.Out.OK("skill %s installed at `%s`", s.Version, i.File)
			return nil
		}
	}
	if err := s.record(append(dirs, dir)); err != nil {
		return err
	}
	s.Out.OK("skill %s installed at `%s`; it follows upgrades of multiversectl", s.Version, i.File)
	return nil
}

func (s *Skills) write(i SkillInstall, body string) error {
	if err := s.Files.MkdirAll(filepath.Dir(i.File)); err != nil {
		return err
	}
	return s.Files.WriteFile(i.File, []byte(s.render(body)), 0o644)
}

// Uninstall removes the skill from dir, only if this tool wrote it.
func (s *Skills) Uninstall(dir string) error {
	i := s.inspect(dir)
	switch {
	case !i.Present:
		s.Out.Info("no skill at `%s`", i.File)
	case !i.Ours:
		return fmt.Errorf("%s was not written by multiversectl; remove it yourself", i.File)
	default:
		if err := s.Files.RemoveAll(filepath.Dir(i.File)); err != nil {
			return err
		}
		s.Out.OK("removed `%s`", i.File)
	}
	var keep []string
	for _, d := range s.recorded() {
		if d != dir {
			keep = append(keep, d)
		}
	}
	return s.record(keep)
}

// Status lists the places a skill is installed: the ones recorded, and each
// agent's own in the home whether or not this tool recorded it.
func (s *Skills) Status() []SkillInstall {
	seen := map[string]bool{}
	var out []SkillInstall
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		if i := s.inspect(dir); i.Present {
			out = append(out, i)
		}
	}
	if dirs, err := s.Dirs([]string{"all"}, ""); err == nil {
		for _, d := range dirs {
			add(d)
		}
	}
	for _, d := range s.recorded() {
		add(d)
	}
	return out
}

// Refresh rewrites installed skills written by another version, so an upgrade
// does not leave an agent reading old advice. It touches only what it wrote and
// installs nothing new. It returns the files it rewrote.
func (s *Skills) Refresh(body string) []string {
	var done []string
	for _, i := range s.Status() {
		if i.Ours && i.Version != s.Version && s.write(i, body) == nil {
			done = append(done, i.File)
		}
	}
	return done
}

// Missing are the agents installed here that read none of the skills this
// tool wrote in the home: the skill was installed before they were, or for
// another agent.
func (s *Skills) Missing() []SkillAgent {
	h, err := s.home()
	if err != nil {
		return nil
	}
	var out []SkillAgent
	for _, a := range s.Detected() {
		reads := false
		for _, d := range append([]string{a.Dir}, a.Also...) {
			if s.inspect(filepath.Join(h, d)).Ours {
				reads = true
			}
		}
		if !reads {
			out = append(out, a)
		}
	}
	return out
}

// Spread writes the skill for the agents installed since it was, in the home:
// whoever installed it there asked for it for their agents, and an agent added
// later is one of them. It does nothing when no copy of the user's own is
// ours, and never writes over a file this tool did not write. It returns the
// files it wrote.
func (s *Skills) Spread(body string) []string {
	h, err := s.home()
	if err != nil {
		return nil
	}
	ours := false
	for _, i := range s.Status() {
		if i.Ours && strings.HasPrefix(i.Dir, h+string(filepath.Separator)) && len(i.Agents) > 0 {
			ours = true
		}
	}
	if !ours {
		return nil
	}
	var done []string
	for _, a := range s.Missing() {
		dirs, _ := s.Dirs([]string{a.Name}, "")
		for _, d := range dirs {
			if i := s.inspect(d); !i.Present && s.write(i, body) == nil {
				done = append(done, i.File)
			}
		}
	}
	return done
}
