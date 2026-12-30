'use strict';
'require view';
'require form';
'require fs';
'require ui';

return view.extend({
	load: function() {
		return fs.read('/tmp/yak-push-bridge.status').catch(function() { return ''; });
	},

	render: function(status) {
		var m, s, o;

		m = new form.Map('yak-push-bridge', _('YAK 推送'),
			_('来电响铃时唤醒 iPhone，App 被划掉也能弹 CallKit。自建推送直连 Apple APNs，不经 Yak 服务器：先在 Yak 的消息推送里打开自建/直连 APNs，把导出的 token、push_secret、alert_token 填到下面。没填 push_secret 时自动走 Yak 中继。') +
			(status ? '<br/>' + _('最近推送：') + status.trim() : ''));

		s = m.section(form.NamedSection, 'main', 'yak-push-bridge', _('设置'));
		s.anonymous = true;

		o = s.option(form.Flag, 'enabled', _('启用'));
		o.rmempty = false;

		o = s.option(form.ListValue, 'push_mode', _('推送方式'));
		o.value('direct', _('直连苹果'));
		o.value('selfhosted', _('自建服务器（失败不退回）'));
		o.value('selfhosted_fallback', _('自建优先（失败退回托管）'));
		o.value('relay', _('托管中继'));
		o.default = 'direct'; o.rmempty = false;
		o.description = _('直连不经 Yak 服务器，来电号码只发给 Apple。自建服务器只管来电唤醒（POST /v1/call）。选「失败不退回」时自建失败就不推，号码不经任何中继、防泄漏；漏接/短信/留言提醒仍走直连或中继回退');

		o = s.option(form.Value, 'self_server_url', _('自建服务器 URL'));
		o.rmempty = true;
		o.placeholder = 'https://push.example.com';
		o.depends('push_mode', 'selfhosted');
		o.depends('push_mode', 'selfhosted_fallback');
		o.description = _('填服务器地址即可，自动请求 /v1/call；须 https（本机回环可用 http）');

		o = s.option(form.Value, 'self_api_key', _('自建服务器 API Key'));
		o.password = true;
		o.rmempty = true;
		o.depends('push_mode', 'selfhosted');
		o.depends('push_mode', 'selfhosted_fallback');

		o = s.option(form.ListValue, 'environment', _('APNs 环境'));
		o.value('production', _('production（App Store 版）'));
		o.value('development', _('development（开发/TestFlight 版）'));
		o.default = 'production'; o.rmempty = false;
		o.description = _('和 Yak 自建推送导出的 environment 一致；填错 token 会被 Apple 拒绝');

		o = s.option(form.Value, 'token', _('PushKit Token'));
		o.password = true;
		o.rmempty = true;
		o.placeholder = _('粘贴 Yak 自建推送导出的 token');

		o = s.option(form.Value, 'push_secret', _('push_secret'));
		o.password = true;
		o.rmempty = true;
		o.placeholder = _('粘贴 Yak 自建推送导出的 push_secret');
		o.description = _('直连来电推送必填，和 token 是同一台设备导出的');

		o = s.option(form.Value, 'alert_token', _('alert_token'));
		o.password = true;
		o.rmempty = true;
		o.placeholder = _('粘贴 Yak 自建推送导出的 alert_token');
		o.description = _('漏接/新短信/语音留言直连提醒用；不填则这些走中继回退');

		o = s.option(form.Flag, 'relay_fallback', _('直连失败回退中继'));
		o.default = '1'; o.rmempty = false;
		o.description = _('关掉后纯直连，直连失败就不推；号码不经 Yak 服务器');

		o = s.option(form.Flag, 'push_voip', _('来电唤醒推送'));
		o.default = '1'; o.rmempty = false;
		o.description = _('来电响铃时唤醒 Yak 弹 CallKit');

		o = s.option(form.Value, 'repeat_interval', _('响铃重复唤醒间隔（秒）'));
		o.datatype = 'uinteger';
		o.default = '15'; o.rmempty = false;
		o.description = _('响铃期间每隔这么久再推一次防丢，同一通电话共用 call_id 会去重；0 为只推一次');

		o = s.option(form.Flag, 'push_missed', _('漏接来电通知'));
		o.default = '1'; o.rmempty = false;
		o.description = _('没接到的来电发一条漏接通知');

		o = s.option(form.Flag, 'push_voicemail', _('新语音留言通知'));
		o.default = '1'; o.rmempty = false;
		o.description = _('语音信箱收到新留言时发一条通知');

		o = s.option(form.Flag, 'push_sms', _('新短信提醒'));
		o.default = '1'; o.rmempty = false;
		o.description = _('只提醒收到新短信；发出的短信不会提醒');

		o = s.option(form.ListValue, 'sms_detail', _('短信提醒内容'));
		o.value('empty', _('只发“新短信”（最隐私）'));
		o.value('sender', _('带发送号码（仅直连）'));
		o.value('full', _('带号码和正文（仅直连）'));
		o.default = 'empty'; o.rmempty = false;
		o.description = _('号码/正文只在直连时发给 Apple；走中继时永远只发“新短信”，不经 Yak 服务器');

		o = s.option(form.ListValue, 'sms_filter_number_mode', _('短信筛选 · 号码'));
		o.value('off', _('关闭筛选'));
		o.value('white', _('白名单：匹配才提醒'));
		o.value('black', _('黑名单：匹配则不提醒'));
		o.default = 'off'; o.rmempty = false;
		o.description = _('正则筛选（可选）：号码和正文的筛选须同时通过。只控制本插件的新短信提醒，SIP 短信直达 Yak 不受影响。');

		o = s.option(form.TextValue, 'sms_filter_number_patterns', _('号码正则 · 每行一条'));
		o.rows = 3; o.rmempty = true;
		o.placeholder = '^106[0-9]+$';
		o.depends('sms_filter_number_mode', 'white');
		o.depends('sms_filter_number_mode', 'black');

		o = s.option(form.ListValue, 'sms_filter_body_mode', _('短信筛选 · 正文'));
		o.value('off', _('关闭筛选'));
		o.value('white', _('白名单：匹配才提醒'));
		o.value('black', _('黑名单：匹配则不提醒'));
		o.default = 'off'; o.rmempty = false;

		o = s.option(form.TextValue, 'sms_filter_body_patterns', _('正文正则 · 每行一条'));
		o.rows = 3; o.rmempty = true;
		o.placeholder = _('欠款') + '\n' + _('信用卡');
		o.depends('sms_filter_body_mode', 'white');
		o.depends('sms_filter_body_mode', 'black');
		o.description = _('每项最多 32 条，每条最多 512 字节。同项内任一行匹配即命中；白名单至少填写一条。使用 POSIX 扩展正则，不加 / 分隔符；数字用 [0-9]。匹配原始号码（包含 +）和完整正文，点号可跨行。');

		o = s.option(form.Flag, 'sms_filter_ignore_case', _('忽略英文字母大小写'));
		o.default = '0'; o.rmempty = false;

		o = s.option(form.Flag, 'show_sim', _('显示来电卡'));
		o.default = '1'; o.rmempty = false;
		o.description = _('来电/漏接/短信/留言号码后标注 -SIM1 / -SIM2');

		o = s.option(form.Flag, 'push_token_report', _('Token 上报接收'));
		o.default = '0'; o.rmempty = false;
		o.description = _('开启后在 Yak 推送页填回调地址 http://192.168.77.1/cgi-bin/yak-token，token/push_secret/alert_token/environment 变化自动更新到这里，不用手动粘。建议同时填下面的回调密钥防局域网里别人乱改');

	o = s.option(form.Value, 'callback_key', _('回调密钥（可选）'));
	o.password = true;
	o.rmempty = true;
	o.placeholder = _('自己编一串字母数字');
	o.description = _('填了之后 Yak 回调地址要改成 http://192.168.77.1/cgi-bin/yak-token?key=你填的密钥，不带或带错一律拒绝；留空则不校验（旧行为）。只用字母和数字');

		o = s.option(form.Value, 'caller_name', _('来电显示名'));
		o.rmempty = true;
		o.placeholder = 'F50';
		o.description = _('来电号码为空时显示这个名字');

		o = s.option(form.Button, '_test_alert', _('测试提醒推送'));
		o.inputtitle = _('发送测试提醒');
		o.onclick = function() {
			return fs.exec('/usr/libexec/yak-push-bridge', ['test-alert']).then(function(res) {
				ui.addNotification(null, E('p', res.code === 0 ? _('测试提醒已发送，看手机通知。') : _('测试提醒发送失败，看系统日志 yak-push-bridge。')), res.code === 0 ? 'info' : 'error');
			});
		};

		o = s.option(form.Button, '_test_voip', _('测试来电推送'));
		o.inputtitle = _('发送测试来电');
		o.description = _('手机会弹一次 CallKit 来电（号码 10000），没有真电话，接听会失败，属正常');
		o.onclick = function() {
			return fs.exec('/usr/libexec/yak-push-bridge', ['test-voip']).then(function(res) {
				ui.addNotification(null, E('p', res.code === 0 ? _('测试来电推送已发送，看手机是否弹 CallKit。') : _('测试来电推送发送失败，看系统日志 yak-push-bridge。')), res.code === 0 ? 'info' : 'error');
			});
		};

		return m.render();
	},

	handleSaveApply: function(ev, mode) {
		return this.super('handleSaveApply', [ev, mode]).then(function() {
			return fs.exec('/etc/init.d/yak-push-bridge', ['restart']);
		}).then(function() {
			ui.addNotification(null, E('p', _('已保存，推送服务已重启。')), 'info');
		});
	}
});
