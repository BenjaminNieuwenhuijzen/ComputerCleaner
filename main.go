// ComputerCleaner is a small Windows app for tidying up a PC: it removes
// temporary files and finds large and duplicate files.
//
// The app is a single executable. It serves its user interface on a
// loopback-only port and shows it in its own window (WebView2).
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/platform"
	"github.com/BenjaminNieuwenhuijzen/ComputerCleaner/internal/server"
)

const version = "1.1.0"

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "adres waarop de interface wordt aangeboden (alleen loopback)")
	browser := flag.Bool("browser", false, "open de interface in de standaardbrowser in plaats van in een eigen venster")
	headless := flag.Bool("headless", false, "start alleen de server en druk het adres af (voor ontwikkeling)")
	flag.Parse()

	host, _, err := net.SplitHostPort(*addr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		fatal("Het adres moet een loopback-adres zijn, bijvoorbeeld 127.0.0.1:0.")
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fatal("ComputerCleaner kon niet starten: " + err.Error())
	}

	srv := server.New(version, func() { os.Exit(0) })
	srv.SetAddr(ln.Addr().String())
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := httpSrv.Serve(ln); err != nil {
			fatal("ComputerCleaner is onverwacht gestopt: " + err.Error())
		}
	}()

	url := srv.URL()
	if *headless {
		fmt.Println(url)
		select {}
	}
	if !*browser && runWindow(url) {
		return
	}
	// No window available (WebView2 missing) or --browser: use a browser tab
	// and stop once that tab has been closed.
	if err := platform.OpenURL(url); err != nil {
		fatal("De interface kon niet worden geopend: " + err.Error())
	}
	srv.WaitIdle(8 * time.Second)
}

func fatal(msg string) {
	platform.ErrorDialog("ComputerCleaner", msg)
	os.Exit(1)
}
