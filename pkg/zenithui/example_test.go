package zenithui_test

import (
	"fmt"
	"log"

	"github.com/shramanb113/ZENITH/pkg/zenith"
	"github.com/shramanb113/ZENITH/pkg/zenithui"
)

// Start serves the dashboard over databases your program already has open, on
// 127.0.0.1 only. The URL holds a secret made for this run: do not log it
// anywhere others can read.
func ExampleStart() {
	db, err := zenith.Open("notes.zdb")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	ui, err := zenithui.Start(zenithui.Options{Databases: map[string]*zenith.DB{"notes": db}})
	if err != nil {
		log.Fatal(err)
	}
	defer ui.Close()

	fmt.Println(ui.URL) // open it in a browser
	fmt.Println("press Enter to stop")
	_, _ = fmt.Scanln()
}
