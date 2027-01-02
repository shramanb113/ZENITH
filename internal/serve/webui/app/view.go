package app

import (
	"github.com/metruzanca/gothic"
	"github.com/metruzanca/gothic/html"
)

// View is the whole screen. Every string it shows is escaped by Gothic; indexed
// text is never inserted as HTML.
func (m Model) View() gothic.Component { return App(m) }

// App renders the model.
func App(model Model) gothic.Component {
	return html.Main(
		html.Attrs{html.Class("shell")},
		html.Header(
			html.Attrs{html.Class("top")},
			html.Div(
				html.Attrs{html.Class("brand")},
				html.Span(html.Attrs{html.Class("mark")}, html.Static("ZENITH")),
				html.Span(html.Attrs{html.Class("tagline")}, html.Static("search your own files, on this machine")),
			),
			html.Label(
				html.Attrs{html.Class("picker")},
				html.Span(nil, html.Static("Collection")),
				html.Select(
					html.Attrs{html.OnChange(func(e gothic.Event) gothic.Msg {
						return CollectionPicked{Name: e.TargetValue()}
					})},
					html.For(model.Overview.Collections, func(name string, i int) gothic.Component {
						return html.Keyed(name, html.Option(
							html.Attrs{html.Bind("value", name), html.Bind("selected", name == model.Overview.Collection)},
							html.Text(name),
						))
					}),
				),
			),
		),
		html.Div(
			html.Attrs{html.Class("search")},
			html.Input(html.Attrs{
				html.Attr("type", "text"),
				html.Attr("aria-label", "Question"),
				html.Attr("placeholder", "Ask a question about your files"),
				html.Attr("autocomplete", "off"),
				html.Attr("autofocus", ""),
				html.Value(model.Query),
				html.OnInput(func(e gothic.Event) gothic.Msg {
					return QueryChanged{Text: e.TargetValue()}
				}),
				html.OnEnter(SearchClicked{}),
			}),
			html.Button(
				html.Attrs{html.Attr("type", "button"), html.OnClick(SearchClicked{})},
				html.Static("Search"),
			),
		),
		html.Div(
			html.Attrs{html.Class("columns")},
			html.Section(
				html.Attrs{html.Class("results"), html.Attr("aria-live", "polite")},
				html.If(model.Error != "",
					html.Div(html.Attrs{html.Class("notice bad")},
						html.Strong(nil, html.Static("That did not work. ")),
						html.Text(model.Error),
					),
					html.Span(nil),
				),
				html.If(model.Searching,
					html.Div(html.Attrs{html.Class("notice loading")},
						html.Span(html.Attrs{html.Class("spinner")}),
						html.Static("Searching…"),
					),
					html.Span(nil),
				),
				html.If(!model.Searching && !model.Answered && model.Error == "" && model.Overview.Empty,
					html.Div(html.Attrs{html.Class("blank")},
						html.H2(nil, html.Static("Nothing is indexed here yet")),
						html.P(nil, html.Static("Add a folder below. Its text files and PDFs become searchable, and nothing leaves this machine.")),
					),
					html.Span(nil),
				),
				html.If(!model.Searching && !model.Answered && model.Error == "" && !model.Overview.Empty,
					html.Div(html.Attrs{html.Class("blank")},
						html.H2(nil, html.Static("Ask your files a question")),
						html.P(nil, html.Static("The best passages come back with the file and line they came from.")),
					),
					html.Span(nil),
				),
				html.If(!model.Searching && model.Answered && len(model.Result.Passages) == 0,
					html.Div(html.Attrs{html.Class("blank")},
						html.H2(nil, html.Static("Nothing relevant found")),
						html.P(nil, html.Static("The answer is probably not in this collection.")),
					),
					html.Span(nil),
				),
				html.If(!model.Searching && model.Answered && model.Result.Weak,
					html.Div(html.Attrs{html.Class("notice weak")},
						html.Strong(nil, html.Static("Low relevance on every source. ")),
						html.Static("The answer is probably not in this collection."),
					),
					html.Span(nil),
				),
				html.If(!model.Searching && model.Answered,
					html.Ol(html.Attrs{html.Class("cards")},
						html.For(model.Result.Passages, func(p Passage, i int) gothic.Component {
							return html.Keyed(p.Key, html.Li(
								html.Attrs{html.Class("card")},
								html.Div(
									html.Attrs{html.Class("cardhead")},
									html.Span(html.Attrs{html.Class("number")}, html.Text(p.N)),
									html.Div(
										html.Attrs{html.Class("cite"), html.Bind("title", p.Path)},
										html.Span(html.Attrs{html.Class("source")}, html.Text(p.Source)),
										html.Span(html.Attrs{html.Class("where")}, html.Text(p.Location)),
									),
									html.Div(
										html.Attrs{html.Class("relevance")},
										html.Span(html.Attrs{html.Class("rlabel")}, html.Static("relevance")),
										html.Tag("progress", html.Attrs{html.Attr("max", "100"), html.Bind("value", p.Percent)}),
										html.Span(html.Attrs{html.Class("score")}, html.Text(p.Score)),
									),
								),
								html.Div(
									html.Attrs{html.Class("text"), html.ClassIf(p.Code, "code")},
									html.For(p.Segments, func(s Segment, j int) gothic.Component {
										return html.Span(html.Attrs{html.ClassIf(s.Hit, "hit")}, html.Text(s.Text))
									}),
								),
							))
						}),
					),
					html.Span(nil),
				),
			),
			html.Aside(
				html.Attrs{html.Class("panel")},
				html.If(!model.Searching && model.Answered && len(model.Result.Passages) > 0,
					html.Div(html.Attrs{html.Class("figures")},
						html.Div(
							html.Attrs{html.Class("figure answer")},
							html.P(html.Attrs{html.Class("caption")}, html.Static("This answer")),
							html.P(html.Attrs{html.Class("value")}, html.Text(model.Result.AnswerTokens)),
							html.P(html.Attrs{html.Class("unit")}, html.Static("tokens")),
						),
						html.Div(
							html.Attrs{html.Class("figure")},
							html.P(html.Attrs{html.Class("caption")}, html.Static("Reading the cited files in full")),
							html.P(html.Attrs{html.Class("value")}, html.Text(model.Result.FullTokens)),
							html.P(html.Attrs{html.Class("unit")}, html.Static("tokens")),
							html.P(html.Attrs{html.Class("detail")}, html.Text(model.Result.Files)),
						),
						html.If(model.Result.Small,
							html.P(html.Attrs{html.Class("notice weak")}, html.Static("These files are small enough to read whole.")),
							html.Span(nil),
						),
						html.Div(
							html.Attrs{html.Class("figure small")},
							html.P(html.Attrs{html.Class("caption")}, html.Static("Search time")),
							html.P(html.Attrs{html.Class("value")}, html.Text(model.Result.Elapsed)),
						),
						html.P(html.Attrs{html.Class("footnote")}, html.Static("Tokens are estimated at four characters each, for the assembled answer and for the indexed text of each cited file.")),
					),
					html.Div(html.Attrs{html.Class("figures idle")},
						html.P(nil, html.Static("Ask a question to see the size of the answer beside the size of the files it cites.")),
					),
				),
				html.If(model.Keyword,
					html.P(html.Attrs{html.Class("notice weak")}, html.Static("Keyword search only: no embedding model is loaded.")),
					html.Span(nil),
				),
			),
		),
		html.Footer(
			html.Attrs{html.Class("bottom")},
			html.Div(
				html.Attrs{html.Class("add")},
				html.Input(html.Attrs{
					html.Class("folder"),
					html.Attr("type", "text"),
					html.Attr("aria-label", "Folder path"),
					html.Attr("placeholder", "Folder on this computer, e.g. C:\\notes or /home/me/notes"),
					html.Value(model.Folder),
					html.OnInput(func(e gothic.Event) gothic.Msg {
						return FolderChanged{Text: e.TargetValue()}
					}),
					html.OnEnter(AddClicked{}),
				}),
				html.Input(html.Attrs{
					html.Class("name"),
					html.Attr("type", "text"),
					html.Attr("aria-label", "Collection name"),
					html.Attr("placeholder", "Collection (folder name)"),
					html.Value(model.NewName),
					html.OnInput(func(e gothic.Event) gothic.Msg {
						return NameChanged{Text: e.TargetValue()}
					}),
					html.OnEnter(AddClicked{}),
				}),
				html.Button(
					html.Attrs{html.Attr("type", "button"), html.OnClick(AddClicked{})},
					html.Static("Add folder"),
				),
			),
			html.Div(
				html.Attrs{html.Class("status"), html.Attr("aria-live", "polite")},
				html.If(model.Adding,
					html.Span(html.Attrs{html.Class("adding")},
						html.Span(html.Attrs{html.Class("spinner")}),
						html.Static("Indexing the folder…"),
					),
					html.Span(nil),
				),
				html.If(model.AddError != "",
					html.Span(html.Attrs{html.Class("bad")}, html.Text(model.AddError)),
					html.Span(nil),
				),
				html.If(model.AddMessage != "",
					html.Span(html.Attrs{html.Class("good")}, html.Text(model.AddMessage)),
					html.Span(nil),
				),
				html.Span(html.Attrs{html.Class("count")}, html.Text(model.Overview.Indexed)),
			),
		),
	)
}
