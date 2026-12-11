package main

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"gopkg.in/gomail.v2"
)

type mailDelivery struct {
	dialer  *gomail.Dialer
	from    string
	to      []string
	subject string
}

// snapshotMailDelivery reads SMTP and email settings under the caller's configMu read lock.
func snapshotMailDelivery() mailDelivery {
	smtp, email := config.SMTP, config.Email
	return mailDelivery{
		dialer:  gomail.NewDialer(smtp.Host, smtp.Port, smtp.User, smtp.Pass),
		from:    email.From,
		to:      append([]string(nil), email.To...),
		subject: email.Subject,
	}
}

func (d mailDelivery) send(subject, body string) error {
	m := gomail.NewMessage()
	m.SetHeader("From", d.from)
	m.SetHeader("To", d.to...)
	m.SetHeader("Subject", subject)
	m.SetBody("text/html", body)
	return d.dialer.DialAndSend(m)
}

const emailDocument = `
<html>
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <style>
    * {
      box-sizing: border-box;
    }
    body {
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif;
      line-height: 1.6;
      color: #000;
      background-color: #fafafa;
      margin: 0;
      padding: 20px;
      font-size: 14px;
    }
    .container {
      max-width: 600px;
      margin: 0 auto;
      background-color: #fff;
      border: 1px solid #e5e5e5;
      border-radius: 8px;
      overflow: hidden;
    }
    .header {
      background-color: #000;
      color: #fff;
      padding: 24px 24px;
      border-bottom: 1px solid #e5e5e5;
    }
    .header h1 {
      margin: 0;
      font-size: 18px;
      font-weight: 600;
      line-height: 1.4;
    }
    .content {
      padding: 24px;
    }
    .section {
      margin-bottom: 24px;
    }
    .section:last-child {
      margin-bottom: 0;
    }
    .label {
      font-size: 12px;
      color: #666;
      text-transform: uppercase;
      letter-spacing: 0.5px;
      margin-bottom: 8px;
      font-weight: 500;
    }
%s    .footer {
      text-align: center;
      padding: 16px;
      color: #666;
      font-size: 12px;
      background-color: #fafafa;
      border-top: 1px solid #e5e5e5;
    }
  </style>
</head>
<body>
  <div class="container">
    <div class="header">
      <h1>%s</h1>
    </div>
    <div class="content">
%s    </div>
    <div class="footer">
      %s
    </div>
  </div>
</body>
</html>
	`

const emailDetailsCSS = `    .%[1]s {
      background-color: #fafafa;
      border: 1px solid #e5e5e5;
      border-radius: 6px;
      padding: 16px;
      margin: 16px 0;
    }
    .%[2]s-item {
      display: flex;
      margin: 8px 0;
      font-size: 13px;
    }
    .%[2]s-item:first-child {
      margin-top: 0;
    }
    .%[2]s-item:last-child {
      margin-bottom: 0;
    }
    .%[2]s-label {
      color: #666;
      min-width: %[3]dpx;
      font-weight: 500;
    }
    .%[2]s-value {
      color: #000;
      flex: 1;%[4]s
    }
`

const startupEmailCSS = `    .status {
      display: inline-block;
      background-color: #000;
      color: #fff;
      padding: 6px 12px;
      border-radius: 4px;
      font-size: 13px;
      font-weight: 500;
    }
    .status.success {
      background-color: #10b981;
    }
`

const emailDetailRow = `%[1]s<div class="%[2]s-item">
%[1]s  <span class="%[2]s-label">%[3]s</span>
%[1]s  <span class="%[2]s-value">%[4]s</span>
%[1]s</div>`

const startupEmailContent = `      <div class="section">
        <div class="label">状态</div>
        <div>
          <span class="status success">运行中</span>
        </div>
      </div>
      <div class="section">
        <div class="label">配置信息</div>
        <div class="info-box">
%s
%s
%s
%s
        </div>
      </div>
      <div class="section">
        <div class="label">说明</div>
        <p style="margin: 8px 0 0 0; color: #666; font-size: 13px; line-height: 1.7;">
          这是一封启动测试邮件，用于验证 SMTP 配置是否正确。如果您收到这封邮件，说明邮件发送功能正常。程序将按照配置的频率自动监控 RSS 源，发现匹配关键词的新帖时会自动发送邮件通知。
        </p>
      </div>
`

const postKeywordsCSS = `    .keywords {
      display: inline-block;
      background-color: #000;
      color: #fff;
      padding: 4px 10px;
      border-radius: 4px;
      font-size: 12px;
      font-weight: 500;
      margin: 4px 4px 4px 0;
    }
`

const postContentCSS = `    .description {
      background-color: #fafafa;
      border-left: 3px solid #000;
      padding: 16px;
      margin: 16px 0;
      font-size: 14px;
      line-height: 1.7;
      color: #333;
    }
    .description p {
      margin: 0;
    }
    .button-wrapper {
      margin-top: 24px;
      padding-top: 24px;
      border-top: 1px solid #e5e5e5;
    }
    .link-button {
      display: inline-block;
      padding: 10px 20px;
      background-color: #000;
      color: #fff !important;
      text-decoration: none;
      border-radius: 6px;
      font-weight: 500;
      font-size: 13px;
      border: 1px solid #000;
      transition: all 0.2s ease;
    }
    .link-button:hover {
      background-color: #333;
      border-color: #333;
    }
`

const postEmailContent = `      <div class="section">
        <div class="label">匹配关键词</div>
        <div>
          %s
        </div>
      </div>
      <div class="meta">
%s%s
%s
%s
      </div>
      <div class="section">
        <div class="label">内容摘要</div>
        <div class="description">
          <p>%s</p>
        </div>
      </div>
      <div class="button-wrapper">
        <a href="%s" class="link-button" target="_blank">查看完整内容 →</a>
      </div>
`

// sendTestEmail 发送测试邮件
func sendTestEmail() error {
	configMu.RLock()
	delivery := snapshotMailDelivery()
	keywords := slices.Clone(config.Keywords)
	configMu.RUnlock()

	styles := startupEmailCSS + fmt.Sprintf(emailDetailsCSS, "info-box", "info", 120, "\n      word-break: break-all;")
	const indent = "          "
	content := fmt.Sprintf(startupEmailContent,
		fmt.Sprintf(emailDetailRow, indent, "info", "RSS 源", formatFeedsForDisplay(getFeeds())),
		fmt.Sprintf(emailDetailRow, indent, "info", "监控关键词", formatKeywordsForDisplay(keywords)),
		fmt.Sprintf(emailDetailRow, indent, "info", "执行频率", getScheduleDesc()),
		fmt.Sprintf(emailDetailRow, indent, "info", "收件人", strings.Join(delivery.to, ", ")),
	)
	footer := "RSS Monitor · " + time.Now().Format("2006-01-02 15:04:05")
	body := fmt.Sprintf(emailDocument, styles, "✅ 程序启动成功", content, footer)
	if err := delivery.send("[RSS Monitor] 程序启动测试邮件", body); err != nil {
		return fmt.Errorf("发送测试邮件失败: %w", err)
	}
	return nil
}

// sendEmail 发送邮件
func sendEmail(item Item, keywords []string, feed RSSFeed) error {
	configMu.RLock()
	delivery := snapshotMailDelivery()
	configMu.RUnlock()

	subject := strings.ReplaceAll(delivery.subject, "{title}", item.Title)
	subject = strings.ReplaceAll(subject, "{source}", feed.Name)

	styles := postKeywordsCSS + fmt.Sprintf(emailDetailsCSS, "meta", "meta", 80, "") + postContentCSS
	const indent = "        "
	content := fmt.Sprintf(postEmailContent,
		formatKeywords(keywords),
		fmt.Sprintf(emailDetailRow, indent, "meta", "来源", feed.Name),
		fmt.Sprintf(emailDetailRow, indent, "meta", "发布时间", item.PubDate),
		fmt.Sprintf(emailDetailRow, indent, "meta", "作者", item.GetCreator()),
		fmt.Sprintf(emailDetailRow, indent, "meta", "分类", item.Category),
		item.Description,
		item.Link,
	)
	body := fmt.Sprintf(emailDocument, styles, item.Title, content, "RSS Monitor")
	if err := delivery.send(subject, body); err != nil {
		return fmt.Errorf("发送邮件失败: %w", err)
	}
	log.Printf("邮件发送成功: %s", item.Title)
	return nil
}

// formatKeywords 格式化关键词为 HTML
func formatKeywords(keywords []string) string {
	var result []string
	for _, kw := range keywords {
		result = append(result, fmt.Sprintf(`<span class="keywords">%s</span>`, kw))
	}
	return strings.Join(result, "")
}

// formatFeedsForDisplayTG 格式化多源信息用于 Telegram 显示
func formatFeedsForDisplayTG(feeds []RSSFeed) string {
	var lines []string
	for _, f := range feeds {
		lines = append(lines, fmt.Sprintf("%s (%s)", escapeHTML(f.Name), escapeHTML(f.URL)))
	}
	return strings.Join(lines, "\n")
}

// formatKeywordsForDisplayTG 格式化关键词列表（含来源）用于 Telegram 显示
func formatKeywordsForDisplayTG(keywords []Keyword) string {
	return escapeHTML(formatKeywordsForDisplay(keywords))
}

// sendTelegramTestMessage 发送 Telegram 启动通知
func sendTelegramTestMessage() error {
	keywords := keywordSnapshot()

	text := fmt.Sprintf(
		"✅ <b>RSS Monitor 启动成功</b>\n\n"+
			"🏷 <b>版本:</b> %s\n"+
			"📡 <b>RSS 源:</b> %s\n"+
			"🔍 <b>监控关键词:</b> %s\n"+
			"⏱ <b>执行频率:</b> %s\n"+
			"🕐 <b>启动时间:</b> %s",
		escapeHTML(version),
		formatFeedsForDisplayTG(getFeeds()),
		formatKeywordsForDisplayTG(keywords),
		escapeHTML(getScheduleDesc()),
		time.Now().Format("2006-01-02 15:04:05"),
	)
	return sendTelegramToAll(text)
}

// sendTelegramNotification 发送 RSS 匹配通知
func sendTelegramNotification(item Item, keywords []string, feed RSSFeed) error {
	escapedKeywords := make([]string, len(keywords))
	for i, kw := range keywords {
		escapedKeywords[i] = escapeHTML(kw)
	}
	text := fmt.Sprintf(
		"🔔 [%s] <b>%s</b>\n\n"+
			"🏷 <b>匹配关键词:</b> %s\n"+
			"👤 <b>作者:</b> %s\n"+
			"📂 <b>分类:</b> %s\n"+
			"🕐 <b>发布时间:</b> %s\n\n"+
			"📄 <b>内容摘要:</b>\n%s\n\n"+
			"🔗 <a href=\"%s\">查看完整内容</a>",
		escapeHTML(feed.Name),
		escapeHTML(item.Title),
		strings.Join(escapedKeywords, ", "),
		escapeHTML(item.GetCreator()),
		escapeHTML(item.Category),
		escapeHTML(item.PubDate),
		escapeHTML(truncateText(stripHTML(item.Description), 300)),
		escapeHTML(item.Link),
	)
	return sendTelegramToAll(text)
}
