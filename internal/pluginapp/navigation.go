package pluginapp

import "github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"

func (p *Plugin) sidebarNav(service Service) []pluginsdk.SidebarNavItem {
	if visibility, ok := service.(interface{ ShowSidebar() bool }); ok && !visibility.ShowSidebar() {
		return []pluginsdk.SidebarNavItem{}
	}
	return p.manifest.SidebarNav
}
