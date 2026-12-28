// Package app wires up the implementations shared by terminal and RPC clients.
// Constructing a runtime does not read bindings or start any external process.
package app

import (
	"io"

	"github.com/dokix2/dk/internal/adapters/bootstrap"
	"github.com/dokix2/dk/internal/adapters/command"
	"github.com/dokix2/dk/internal/adapters/githubcli"
	"github.com/dokix2/dk/internal/adapters/inventory"
	"github.com/dokix2/dk/internal/adapters/scheduler"
	"github.com/dokix2/dk/internal/adapters/services"
	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/environment"
	"github.com/dokix2/dk/internal/schedule"
	"github.com/dokix2/dk/internal/service"
)

// Set by the release build. Development builds require an explicit source.
var releaseSource string
var releaseAccess string

type Runtime struct {
	Self      environment.SelfUpdater
	Machines  environment.MachineService
	Paths     config.Paths
	Version   string
	Core      environment.CoreManager
	Installer environment.CoreInstaller
	Apps      environment.AppProvider
	Catalog   environment.Catalog
	Resources environment.ResourceService
	Commands  environment.CommandService
	Schedules schedule.Service
	Services  service.Manager
}

// Headless never passes the protocol's input or output to a child process.
func Headless(p config.Paths, version string) Runtime {
	return Terminal(p, version, nil, nil)
}

func Terminal(p config.Paths, version string, in io.Reader, log io.Writer) Runtime {
	installer := bootstrap.Installer{Home: p.Home, In: in, Log: log}
	provider := bootstrap.Versions{Installer: installer}
	commands := environment.CommandService{Paths: p, Version: version, Runner: command.Process{}}
	schedulerAdapter := scheduler.New(p)
	var releases environment.SelfReleaseSource = githubcli.Releases{Home: p.Home}
	if releaseAccess == "public" && releaseSource != "" {
		releases = githubcli.PublicReleases{}
	}
	return Runtime{
		Paths: p, Version: version,
		Machines:  environment.MachineService{Paths: p, Probe: inventory.Check{Subject: "bootstrap"}},
		Self:      environment.NewSelfUpdater(p, version, releaseSource, releases),
		Core:      environment.CoreManager{Paths: p, Source: provider, Installer: provider},
		Installer: installer,
		Apps:      bootstrap.Apps{Installer: installer},
		Catalog:   environment.NewCatalog(p),
		Resources: environment.ResourceService{Paths: p, Version: version},
		Schedules: schedule.Service{Catalog: environment.ScheduleCatalog{Paths: p}, Native: schedulerAdapter, Store: environment.ScheduleStore{Paths: p}, Executor: commands, Backend: schedulerAdapter},
		Services:  service.Manager{Store: environment.ServiceStore{Paths: p}, Backend: services.New(p)},
		Commands:  commands,
	}
}
