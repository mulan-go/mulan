package mulan_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mulan-go/mulan/app"
	"github.com/mulan-go/mulan/app/service"
)

type webService struct {
	*http.Server
}

var _ service.Servicer = (*webService)(nil)

func (s *webService) Serve() error {
	err := s.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func Example() {
	var cfg struct {
		Web struct {
			Port int `json:"port"`
		} `json:"web"`
	}
	cfg.Web.Port = 8080
	app := mulan.New(&mulan.Meta{Name: "demo", Version: "1.0.0"}, &cfg)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "Hello, Mulan!")
	})
	app.SetPreInit(func(context.Context) error {
		// Construct the service after configuration has been loaded.
		app.AddService(&webService{&http.Server{
			Addr:              fmt.Sprintf("127.0.0.1:%d", cfg.Web.Port),
			Handler:           mux,
			ReadHeaderTimeout: 5 * time.Second,
		}})
		return nil
	})
	if err := app.Execute(context.Background()); err != nil {
		panic(err)
	}
}
