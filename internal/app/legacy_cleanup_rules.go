package app

// Only loaded for already-installed official 1.0.0 snapshots. New installations
// obtain these groups from the versioned official pack instead of the binary.
func legacyCleanupRules() []appPreset {
	return []appPreset{
		{ID: "dev-cache", Name: tr("开发工具缓存与构建产物"), Query: "rule:xcode or rule:swift or rule:rust or rule:gradle or rule:node-build or rule:python-cache or rule:python-build or rule:python-bytecode or rule:package-cache"},
		{ID: "dev-dependencies", Name: tr("项目依赖与虚拟环境（需要重新安装）"), Query: "rule:node_modules or rule:venv"},
	}
}
