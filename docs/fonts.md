# 终端字体

`fileclean -h` 使用普通文本输出。若帮助中的中文也呈现宋体、笔画不一致或过度描粗，原因位于终端字体选择和回退；改变 TUI 的选中标记或字重不能解决字体家族问题。

列表已恢复圆圈选择标记和原有字重。程序不修改终端字体，不内置字体，也不在启动时改终端配置。

## Ghostty

Ghostty 默认字体未覆盖的字符会选择后备字体。macOS 可以把中文明确映射到系统自带的苹方，并关闭额外描粗：

```ini
font-thicken = false
font-codepoint-map = U+2E80-U+9FFF,U+F900-U+FAFF,U+FF00-U+FFEF=PingFang SC
```

示例见 [ghostty-fonts.conf](../examples/ghostty-fonts.conf)。这是可选的终端配置，需要合并到用户自己的 Ghostty 配置中。

可先检查字体是否可用：

```sh
ghostty +list-fonts --family='PingFang SC'
ghostty +show-config
```

macOS 常见配置路径是 `~/Library/Application Support/com.mitchellh.ghostty/config.ghostty`。修改前应备份。按 `Cmd+Shift+,` 重载配置，然后新建标签页或窗口；`font-codepoint-map` 只对新终端生效。字体家族、字号和描粗均由终端负责。
