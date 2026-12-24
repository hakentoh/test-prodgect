package paint

// CellKey 把格坐标压成 int64，供需要整数格键的诊断与工具使用。
func CellKey(gx, gz int) int64 { return int64(gx)*100000 + int64(gz) }
