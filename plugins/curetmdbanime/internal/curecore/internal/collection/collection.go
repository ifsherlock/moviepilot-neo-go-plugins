package collection

// 是一个泛型集合类型
type Set[T comparable] map[T]struct{}

// 创建一个新的集合
func NewSet[T comparable](items ...T) Set[T] {
	s := make(Set[T])
	for _, item := range items {
		s.Add(item)
	}
	return s
}

// 添加元素到集合
func (s Set[T]) Add(item T) {
	s[item] = struct{}{}
}

// 检查元素是否在集合中
func (s Set[T]) Contains(item T) bool {
	_, exists := s[item]
	return exists
}

// 返回两个集合的差集（s - other）
func (s Set[T]) Difference(other Set[T]) Set[T] {
	result := NewSet[T]()
	for item := range s {
		if !other.Contains(item) {
			result.Add(item)
		}
	}
	return result
}

// 将集合转换为切片
func (s Set[T]) ToSlice() []T {
	result := make([]T, 0, len(s))
	for item := range s {
		result = append(result, item)
	}
	return result
}

// getString 从 map 中安全地获取 string 值
func GetString(data map[string]any, key string) string {
	if val, ok := data[key].(string); ok {
		return val
	}
	if ptr, ok := data[key].(*string); ok && ptr != nil {
		return *ptr
	}
	return ""
}

// getInt 从 map 中安全地获取 int 值
func GetInt(data map[string]any, key string) int {
	if val, ok := data[key].(float64); ok {
		return int(val)
	}
	if val, ok := data[key].(int); ok {
		return val
	}
	if ptr, ok := data[key].(*int); ok && ptr != nil {
		return *ptr
	}
	return -1
}
