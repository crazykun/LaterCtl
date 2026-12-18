package config

import (
	"strconv"

	"gopkg.in/yaml.v3"
)

// UpdateDatabaseConfig 将默认数据库配置写回配置文件并同步到内存配置
func UpdateDatabaseConfig(db DatabaseConfig) error {
	err := updateConfigFile(func(root *yaml.Node) error {
		doc := root.Content[0]
		databaseNode := ensureMappingChild(doc, "database")
		defaultNode := ensureMappingChild(databaseNode, "default")

		setScalarChild(defaultNode, "host", db.Host, "!!str")
		setScalarChild(defaultNode, "port", strconv.Itoa(db.Port), "!!int")
		setScalarChild(defaultNode, "user", db.User, "!!str")
		setScalarChild(defaultNode, "pwd", db.Password, "!!str")
		setScalarChild(defaultNode, "name", db.Name, "!!str")
		return nil
	})
	if err != nil {
		return err
	}

	if GlobalConfig != nil {
		if GlobalConfig.Database == nil {
			GlobalConfig.Database = make(map[string]DatabaseConfig)
		}
		GlobalConfig.Database["default"] = db
	}
	return nil
}
