package model

import (
	"fmt"

	"github.com/mitchellh/mapstructure"
)

type IntPair struct {
	Season  int `json:"season"`
	Episode int `json:"episode"`
}

// 使用 mapstructure 解码 map[string]any 到目标结构体
func decodeWithMapstructure(rawData map[string]any, result any) error {
	err := mapstructure.Decode(rawData, result)
	if err != nil {
		return fmt.Errorf("mapstructure.Decode 解码失败: %w", err)
	}
	return nil
}
