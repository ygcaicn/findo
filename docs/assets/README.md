# 宣发配图

- `banner.svg` / `banner.en.svg`：中文 / 英文 README 横幅，1280 × 400。
- `social-card.svg` / `social-card.en.svg`：中文 / 英文可编辑社交分享卡片，1280 × 640。
- `social-card.png` / `social-card.en.png`：中文 / 英文 PNG，供 GitHub Social preview 和社交平台上传。

品牌主张：让软件、Agent 产生的垃圾无处遁形，让有价值的文件一直被记得。

配图使用 SVG 文字与几何图形，不包含实际产品截图。字体随渲染环境回退。修改 SVG 后，在 macOS 重新导出并检查尺寸：

```sh
sips -s format png docs/assets/social-card.svg --out docs/assets/social-card.png
sips -s format png docs/assets/social-card.en.svg --out docs/assets/social-card.en.png
sips -g pixelWidth -g pixelHeight docs/assets/social-card.png
sips -g pixelWidth -g pixelHeight docs/assets/social-card.en.png
```

卡片上的千万级表述来自合成记录的交互基准，具体范围见[性能报告](../performance.md)。
