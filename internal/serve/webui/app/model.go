package app

import "github.com/metruzanca/gothic"

// Model is the state of the one screen.
type Model struct {
	Overview Overview
	Keyword  bool // no embedding model: keyword search only

	Query     string
	Searching bool
	Asked     int // numbers searches, so a late answer to an old one is dropped
	Answered  bool
	Result    SearchResult
	Error     string

	Folder     string
	NewName    string
	Adding     bool
	AddMessage string
	AddError   string
}

// Messages.
type (
	QueryChanged  struct{ Text string }
	SearchClicked struct{}
	Searched      struct {
		Asked  int
		Result SearchResult
	}
	SearchFailed struct {
		Asked   int
		Message string
	}
	CollectionPicked struct{ Name string }
	OverviewLoaded   struct{ Overview Overview }
	FolderChanged    struct{ Text string }
	NameChanged      struct{ Text string }
	AddClicked       struct{}
	Added            struct{ Result AddResult }
	AddFailed        struct{ Message string }
)

// Init does nothing: the server renders the first state.
func (m Model) Init() gothic.Cmd { return nil }

// Update handles one message.
func (m Model) Update(msg gothic.Msg) (gothic.Model, gothic.Cmd) {
	switch msg := msg.(type) {
	case QueryChanged:
		m.Query = msg.Text
	case SearchClicked:
		if m.Query == "" || m.Overview.Collection == "" {
			return m, nil
		}
		m.Asked++
		m.Searching = true
		m.Error = ""
		asked := m.Asked
		args := SearchArgs{Collection: m.Overview.Collection, Query: m.Query}
		return m, func() gothic.Msg {
			result, err := Search(args)
			if err != nil {
				return SearchFailed{Asked: asked, Message: err.Error()}
			}
			return Searched{Asked: asked, Result: result}
		}
	case Searched:
		if msg.Asked == m.Asked {
			m.Searching = false
			m.Answered = true
			m.Result = msg.Result
		}
	case SearchFailed:
		if msg.Asked == m.Asked {
			m.Searching = false
			m.Answered = false
			m.Error = msg.Message
		}
	case CollectionPicked:
		m.Overview.Collection = msg.Name
		m.Asked++
		m.Searching = false
		m.Answered = false
		m.Error = ""
		m.AddMessage = ""
		m.AddError = ""
		args := OverviewArgs{Collection: msg.Name}
		asked := m.Asked
		return m, func() gothic.Msg {
			o, err := Describe(args)
			if err != nil {
				return SearchFailed{Asked: asked, Message: err.Error()}
			}
			return OverviewLoaded{Overview: o}
		}
	case OverviewLoaded:
		if msg.Overview.Collection == m.Overview.Collection {
			m.Overview = msg.Overview
		}
	case FolderChanged:
		m.Folder = msg.Text
	case NameChanged:
		m.NewName = msg.Text
	case AddClicked:
		if m.Folder == "" || m.Adding {
			return m, nil
		}
		m.Adding = true
		m.AddError = ""
		m.AddMessage = ""
		args := AddArgs{Path: m.Folder, Collection: m.NewName}
		return m, func() gothic.Msg {
			result, err := AddFolder(args)
			if err != nil {
				return AddFailed{Message: err.Error()}
			}
			return Added{Result: result}
		}
	case Added:
		m.Adding = false
		m.Folder = ""
		m.NewName = ""
		m.AddMessage = msg.Result.Message
		m.Overview = msg.Result.Overview
		m.Asked++
		m.Searching = false
		m.Answered = false
		m.Error = ""
	case AddFailed:
		m.Adding = false
		m.AddError = msg.Message
	}
	return m, nil
}
