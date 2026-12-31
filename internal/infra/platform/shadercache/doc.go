// Package shadercache 让 Windows 用户不必在自己电脑上编译复杂的着色器。
//
// Windows 自带的着色器编译器处理天气、黑洞这类画面要二三十秒，首次用到时界面会跟着卡住。编译结果不挑显卡，
// 因此随安装包带上，在各界面包初始化之前放进 MyGo 的磁盘缓存。放不进去或对不上时，MyGo 会照旧现场编译。
//
// 本包只依赖标准库和原子落盘，由主壳匿名导入即可生效；compiled 目录的生成与过期检查见
// internal/app/shell/packaged_shaders_windows_test.go。
package shadercache
