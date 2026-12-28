package bootstrap

import (
	"context"

	scraperlocal "github.com/fnMrRice/MusicFS-server/plugins/scraper/local"
	"github.com/fnMrRice/MusicFS-server/sdk/instanceid"
	"github.com/fnMrRice/MusicFS-server/src/app/api"
	"github.com/fnMrRice/MusicFS-server/src/core/config"
	"github.com/fnMrRice/MusicFS-server/src/library"
	"github.com/fnMrRice/MusicFS-server/src/library/contenttypes"
	"github.com/fnMrRice/MusicFS-server/src/library/personal"
	"github.com/fnMrRice/MusicFS-server/src/library/workpackages"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
	"github.com/fnMrRice/MusicFS-server/src/plugins/builtinplugins"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugindb"
	"github.com/fnMrRice/MusicFS-server/src/storage"
)

// configureWorks 在装配层注册作品库插件。
func configureWorks(ctx context.Context, cfg config.Config, handler *api.Server, repository storage.Backend, sources *library.Service) (func(), error) {
	plugins := builtinplugins.ContentTypes()
	registry, err := contenttypes.New(plugins...)
	if err != nil {
		return nil, err
	}
	person := personal.New(repository)

	var states []plugindb.Backend
	closeHistory := func() {
		for _, state := range states {
			_ = state.Close()
		}
	}
	for _, d := range plugins {
		if d.Library == nil || !d.Library.SeparateHistory {
			continue
		}

		state, err := plugindb.OpenBackend(ctx, config.PluginDatabaseBackend(cfg), config.PluginDatabasePath(cfg),
			d.PluginID, instanceid.Canonical("content-"+d.ID))
		if err != nil {
			closeHistory()
			return nil, err
		}
		states = append(states, state)
		person.RegisterHistory(d.ID, d.History(state))
		if err := person.DeliverHistory(ctx, "", d.ID); err != nil {
			closeHistory()
			return nil, err
		}
	}
	handler.RegisterPersonal(person)
	handler.RegisterWorks(works.New(repository, registry))
	handler.RegisterWorkPackages(workpackages.New(repository, repository, sources, registry, scraperlocal.EmbeddedArtwork))
	return closeHistory, nil
}
