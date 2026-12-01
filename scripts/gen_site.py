#!/usr/bin/env python3
"""Generate Portico landing pages (en, zh) into <repo>/docs."""
import sys, pathlib, html

REPO = pathlib.Path(sys.argv[1])
GH = "https://github.com/caoergou/portico"

LOGO = """<svg viewBox="0 0 120 96" aria-hidden="true" class="logo">
<path d="M8 30 L60 6 L112 30 Z" fill="none" stroke="currentColor" stroke-width="5" stroke-linejoin="round"/>
<rect x="8" y="34" width="104" height="6" rx="2" fill="currentColor"/>
<g fill="currentColor"><rect x="16" y="44" width="10" height="38" rx="2"/><rect x="36" y="44" width="10" height="38" rx="2"/>
<rect x="55" y="44" width="10" height="38" rx="2" class="accent"/><rect x="74" y="44" width="10" height="38" rx="2"/><rect x="94" y="44" width="10" height="38" rx="2"/></g>
<rect x="4" y="84" width="112" height="7" rx="2" fill="currentColor"/></svg>"""

T = {
"en": dict(
  lang="en", other_href="zh/", other="中文", root="", title="Portico — one entrance to every AI capability",
  desc="Open-source enterprise AI gateway: models, search, image generation, MCP servers, skills and sandboxes as plugins, with one identity, one entitlement model and one meter.",
  status="Vision stage · design open for feedback",
  h1="One entrance to every AI capability your company buys.",
  lead="Portico is an open-source enterprise AI gateway. Models, web search, image generation, MCP servers, agent skills and sandboxes are all plugins. Buy each once, decide who may use it, meter every call. Employees find it in one catalog and connect it to their agent with one command.",
  cta1="Star on GitHub", cta2="Read the design",
  today_h="Today", today=["A model relay, billed in tokens","Search and image APIs, one invoice each","MCP servers hand-wired on every laptop","Personal tokens pasted into config files","Skills copied around in chat"],
  with_h="With Portico", with_=["One sign-in through your OIDC provider","One catalog of everything the company bought","One entitlement model, down to single MCP tools","Per-user tokens kept in a vault, injected per call","One meter for tokens, calls, images and seconds"],
  cols_h="Five kinds of capability, one roof", cols_lead="Each column is a plugin kind. Add a vendor or a server by installing a plugin, not by changing the gateway.",
  cols=[("Models","Claude, GPT, DeepSeek, Qwen","OpenAI / Anthropic API","tokens"),
        ("Capability APIs","Web search, image generation, OCR, speech","MCP tool · REST · stand-in tool","calls · images · seconds"),
        ("MCP servers","Docs, issue trackers, internal data","One aggregated endpoint, tools on demand","calls"),
        ("Skills","Coding standards, release runbooks","A catalog agents read when a task fits","reads"),
        ("Sandboxes","Code execution, headless browser","Isolated sessions, egress back through Portico","seconds")],
  planned="planned",
  cat_h="Ask for “search”, not for a vendor",
  cat_lead="Search and image generation each have one standard interface. Vendors are adapter plugins behind it. Portico picks one by your order and price, rests a vendor that is rate-limited, and records what it cost.",
  cat_user="Employee asks", cat_user_v="web_search(query)", cat_gw="Portico picks", cat_gw_v="order · price · fallback",
  flow_h="Every call, five steps", flow=[("Identify","Gateway key or OIDC token → a person"),("Entitle","May this person use this capability, this tool?"),("Reserve","Hold the expected units against the quota"),("Call","Inject the company key or the person's own token"),("Meter","Settle units and cost in one ledger")],
  arch_h="Architecture", arch_lead="Two programs. A stateless data plane serves traffic and scales out. A control plane owns the catalog, supply, entitlements, the credential vault and the ledger. Identity is only OIDC.",
  a_clients="Clients", a_c1="Coding agents", a_c2="Scripts & CI", a_c3="Catalog portal", a_dp="Data plane · stateless", a_d=["Model proxy","Capability APIs","MCP endpoint","Skill reads"],
  a_cp="Control plane", a_p=["Catalog & plugins","Supply ledger","Entitlements & quotas","Credential vault","Metering & chargeback"], a_idp=("Your OIDC","provider"), a_v=("Vendors &","MCP servers"),
  man_h="A plugin is one file", man_lead="This one adds a search vendor: where to call it, what the company bought, how to meter it, who gets it by default.",
  man_more="Three worked examples", pr_h="Design principles",
  tr_h="Open to plugins, not to their mistakes", tr_lead="A shared gateway sees every employee's requests and credentials. How open a plugin can be depends on who wrote it and what it can see.",
  tr_cols=("Tier","Who writes it","Runs","Sees"), tr=[("Manifest","Admins","no code","its manifest"),("Adapter","Anyone, reviewed","own container, any language","one call and its one credential"),("Built-in hook","Core team","in the Go data plane","everything"),("Third-party hook · reserved","Anyone","WASM sandbox","only what the host hands it")],
  tr_more="Plugin model, hooks and why Go",
  pr=[("Everything is a plugin","Even built-ins. Off means gone: nothing listed, nothing called."),("Standard edges","OpenAI / Anthropic APIs, MCP, Agent Skills. Any client that speaks them works."),("Adapters out of process","A misbehaving vendor adapter crashes alone, never the gateway."),("One meter for every unit","Tokens, calls, images and seconds in one ledger. Chargeback is one query."),("Least privilege to the tool","Read and write tools of an MCP server are granted separately.")],
  rm_h="Roadmap", rm=["Data plane skeleton: OIDC login, gateway keys, model proxy, meter rows","Plugin manifest v1 and loader","Category interfaces: web-search@1, image-generation@1","Aggregated MCP endpoint with per-user OAuth injection","Skill catalog and distribution","Catalog portal and admin console","Sandboxes as a capability kind"],
  join_h="The design is open", join="No Go required. Share your use case, poke holes in the design, or write a manifest for a vendor you use.", join_cta="Share a use case", join_cta2="Discussions", join_cta3="Write a plugin manifest",
  foot="Apache-2.0", foot_ack="Acknowledgments", foot_ack_txt="Built on ideas from magpie, DeepSeek Harness, models.dev, MCP, Agent Skills and more",
),
"zh": dict(
  lang="zh-CN", other_href="../", other="English", root="../", title="Portico：公司 AI 能力的统一入口",
  desc="开源企业 AI 网关：模型、搜索、生图、MCP 服务、技能和沙盒都是插件，同一套身份、授权和计量。",
  status="愿景阶段 · 设计公开征求意见",
  h1="公司采购的每一种 AI 能力，都从这一个入口进。",
  lead="Portico 是开源的企业 AI 网关。模型、网页搜索、生图、MCP 服务、agent 技能和沙盒都是插件：公司统一采购，统一决定谁能用，每次调用都计量。员工在一个目录里找到能力，一条命令接进自己的 agent。",
  cta1="去 GitHub 点 Star", cta2="阅读设计",
  today_h="现在", today=["一个模型中转站，按 token 计费","搜索、生图 API，各开各的发票","MCP 服务在每台电脑上手工配置","个人令牌贴在配置文件里","技能在聊天群里来回复制"],
  with_h="用 Portico", with_=["用公司 OIDC 账号登录一次","一个目录列出公司买的全部能力","一套授权，细到单个 MCP 工具","个人令牌存保险箱，调用时注入","token、次、张、秒记在同一本账"],
  cols_h="五类能力，一个屋檐", cols_lead="每根柱子是一类插件。加一家厂商、一个服务，装插件就行，不用改网关。",
  cols=[("模型","Claude、GPT、DeepSeek、Qwen","OpenAI／Anthropic API","token"),
        ("能力 API","网页搜索、生图、OCR、语音","MCP 工具 · REST · 替身工具","次 · 张 · 秒"),
        ("MCP 服务","文档、工单、内部数据","一个聚合入口，工具按需取","次"),
        ("技能","代码规范、发版手册","技能目录，agent 用到才读","读取次数"),
        ("沙盒","代码执行、无头浏览器","按会话隔离，出网回到 Portico","秒")],
  planned="规划中",
  cat_h="要的是「搜索」，不是某一家厂商",
  cat_lead="搜索、生图各有一个标准接口，厂商是背后的适配插件。Portico 按你定的顺序和价格挑一家，被限流就换下一家，并记下花了多少。",
  cat_user="员工调用", cat_user_v="web_search(query)", cat_gw="Portico 选择", cat_gw_v="顺序 · 价格 · 兜底",
  flow_h="每次调用，五步", flow=[("认人","网关 key 或 OIDC 令牌 → 具体的人"),("查授权","这个人能用这种能力、这个工具吗"),("预扣","按额度先扣下预计用量"),("调用","注入公司 key 或本人令牌"),("计量","用量和成本记进同一本账")],
  arch_h="架构", arch_lead="两个程序：数据面不存状态，负责处理流量，可横向扩；管理面负责目录、供给、授权、凭证保险箱和账本。身份只走 OIDC。",
  a_clients="客户端", a_c1="编程 agent", a_c2="脚本与 CI", a_c3="能力目录", a_dp="数据面 · 无状态", a_d=["模型代理","能力 API","MCP 入口","技能读取"],
  a_cp="管理面", a_p=["目录与插件","供给台账","授权与额度","凭证保险箱","计量与分摊"], a_idp=("你的 OIDC","身份源"), a_v=("厂商与","MCP 服务"),
  man_h="一个插件就是一个文件", man_lead="这份清单接入一家搜索厂商：去哪调、公司买了什么、怎么计量、默认给谁。",
  man_more="三个完整例子", pr_h="设计原则",
  tr_h="对插件开放，但不为插件的错误买单", tr_lead="共用的网关能看到所有员工的请求和凭证。插件能开放到什么程度，取决于谁写的、能看到什么。",
  tr_cols=("层","谁能写","跑在哪","能看到什么"), tr=[("只写清单","管理员","不运行代码","只有清单"),("适配器","任何人，审核后上架","独立容器，任意语言","这一次调用和它的那一个凭证"),("内置钩子","核心团队","Go 数据面内","全部"),("第三方钩子 · 预留","任何人","WASM 沙箱","宿主给它的字段")],
  tr_more="插件模型、钩子约定与为什么用 Go",
  pr=[("一切皆插件","内置功能也是。关掉就是没有：不列出，也不调用。"),("边界用标准协议","OpenAI／Anthropic API、MCP、Agent Skills，会说这些协议的客户端都能接。"),("适配器在进程外","某家厂商的适配器出问题只崩它自己，不拖垮网关。"),("所有单位一本账","token、次、张、秒记在一起，按部门分摊只要一次查询。"),("最小权限到工具","同一个 MCP 服务的只读和可写工具分开授权。")],
  rm_h="路线图", rm=["数据面骨架：OIDC 登录、网关 key、模型代理、计量记录","插件清单 v1 与加载器","类目接口：web-search@1、image-generation@1","聚合 MCP 入口与按人 OAuth 注入","技能目录与分发","能力目录门户与管理后台","沙盒作为一类能力"],
  join_h="设计是公开的", join="不会 Go 也能参与：讲讲你的使用场景、挑设计的毛病，或者给你用的厂商写一份清单。", join_cta="讲讲使用场景", join_cta2="讨论区", join_cta3="写一份插件清单",
  foot="Apache-2.0", foot_ack="致谢", foot_ack_txt="借鉴了 magpie、DeepSeek Harness、models.dev、MCP、Agent Skills 等项目",
),
}

MANIFEST = """id: search-tavily
kind: tool
category: web-search@1
upstream:
  url: https://api.tavily.com/search
provides: { mcp_tool: web_search, rest: /v1/search }
supply:
  api_key: { secret: true }
  egress: proxy-overseas
meter:
  - dim: credit
    quantity: response.usage.credits
    price: { currency: USD, per_unit: 0.008 }
credential: org
defaults: { entitled: everyone, quota: { credits_per_day: 200 } }"""

CSS = """
:root{--bg:#f6f1e7;--paper:#fffdf8;--ink:#2a241d;--mute:#6f6558;--line:#e2d8c6;--acc:#b4532a;--acc-soft:#f3dccd;--teal:#2f6f6a;--teal-soft:#dcebe8;--code:#2a241d;--codefg:#f6eddf}
@media (prefers-color-scheme:dark){:root{--bg:#171410;--paper:#211c17;--ink:#efe6d8;--mute:#a89c8b;--line:#3a3229;--acc:#e07a4b;--acc-soft:#3d2619;--teal:#6fb5ad;--teal-soft:#1b302d;--code:#0f0d0a;--codefg:#efe6d8;color-scheme:dark}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--ink);font:17px/1.65 "IBM Plex Sans","Noto Sans SC","PingFang SC",system-ui,sans-serif}
.serif{font-family:"Fraunces","Noto Serif SC","Songti SC",Georgia,serif}
a{color:var(--acc)}
.wrap{max-width:1080px;margin:0 auto;padding-inline:24px}
nav{display:flex;align-items:center;justify-content:space-between;padding-block:20px}
nav .brand{display:flex;align-items:center;gap:10px;font-weight:700;font-size:20px;color:var(--ink);text-decoration:none}
nav .brand svg{width:34px;color:var(--ink)}
nav .links a{margin-left:20px;color:var(--mute);text-decoration:none;font-size:15px}
nav .links a:hover{color:var(--ink)}
.logo .accent{fill:var(--acc)}
header.hero{padding-block:56px 72px;display:grid;grid-template-columns:1.35fr 1fr;gap:48px;align-items:center}
.pill{display:inline-block;font-size:13px;padding:4px 12px;border-radius:99px;background:var(--acc-soft);color:var(--acc);font-weight:600;margin-bottom:18px}
h1{font-size:clamp(34px,5vw,54px);line-height:1.12;margin:0 0 20px;letter-spacing:-.01em}
.lead{font-size:19px;color:var(--mute);margin:0 0 30px;max-width:60ch}
.btn{display:inline-block;padding:12px 22px;border-radius:10px;font-weight:600;text-decoration:none;margin:0 10px 10px 0}
.btn.primary{background:var(--ink);color:var(--bg)}.btn.ghost{border:1.5px solid var(--ink);color:var(--ink)}
.hero-art{color:var(--ink)}.hero-art svg{width:100%;max-width:360px;display:block;margin:auto}
section{padding-block:64px;border-top:1px solid var(--line)}
h2{font-size:clamp(26px,3.4vw,36px);margin:0 0 12px;line-height:1.2}
.sub{color:var(--mute);max-width:62ch;margin:0 0 34px}
.vs{display:grid;grid-template-columns:1fr 1fr;gap:22px}
.card{background:var(--paper);border:1px solid var(--line);border-radius:16px;padding:24px}
.vs h3{margin:0 0 12px;font-size:20px}
.vs ul{margin:0;padding:0;list-style:none}.vs li{padding:9px 0;border-bottom:1px dashed var(--line)}.vs li:last-child{border:0}
.vs .before li::before{content:"✕";color:var(--mute);margin-right:10px}
.vs .after{border-color:var(--teal);box-shadow:0 0 0 3px var(--teal-soft)}
.vs .after li::before{content:"✓";color:var(--teal);font-weight:700;margin-right:10px}
.portico{background:var(--paper);border:1px solid var(--line);border-radius:18px;padding:28px 24px 20px}
.pediment{height:56px;background:var(--ink);clip-path:polygon(0 100%,50% 0,100% 100%);border-radius:4px;margin-inline:-6px}
.entab{height:12px;background:var(--ink);margin:6px -6px 18px;border-radius:3px}
.cols{display:grid;grid-template-columns:repeat(5,1fr);gap:14px}
.col{border-left:3px solid var(--ink);border-right:3px solid var(--ink);padding:14px 12px;text-align:center;display:flex;flex-direction:column;gap:6px;min-height:230px}
.col h3{margin:0;font-size:18px}.col .ex{font-size:14px;color:var(--mute)}.col .how{font-size:14px;margin-top:auto}
.col .unit{font-size:12px;font-weight:700;color:var(--teal);background:var(--teal-soft);border-radius:99px;padding:2px 8px;align-self:center}
.col.mid{border-color:var(--acc)}.col.plan{opacity:.75;border-style:dashed}.col .tag{font-size:11px;color:var(--acc);text-transform:uppercase;letter-spacing:.08em}
.stylo{height:12px;background:var(--ink);margin:18px -6px 0;border-radius:3px}
.cat{display:grid;grid-template-columns:1fr 40px 1fr 40px 1fr;align-items:center;gap:8px}
.cat .arr{text-align:center;color:var(--acc);font-size:26px;font-weight:700}
.cat .k{font-size:13px;color:var(--mute)}.cat code{font-size:15px}
.vend{display:flex;flex-direction:column;gap:8px}.vend span{background:var(--paper);border:1px solid var(--line);border-radius:10px;padding:8px 12px;text-align:center}
.flow{display:grid;grid-template-columns:repeat(5,1fr);gap:0;counter-reset:s}
.step{position:relative;padding:20px 16px;background:var(--paper);border:1px solid var(--line);margin-right:-1px}
.step:first-child{border-radius:14px 0 0 14px}.step:last-child{border-radius:0 14px 14px 0}
.step::before{counter-increment:s;content:counter(s);display:inline-grid;place-items:center;width:28px;height:28px;border-radius:50%;background:var(--acc);color:#fff;font-weight:700;font-size:14px;margin-bottom:8px}
.step h3{margin:0 0 4px;font-size:18px}.step p{margin:0;font-size:14px;color:var(--mute)}
.arch{overflow-x:auto}.arch svg{min-width:760px;width:100%;height:auto}
.arch .box{fill:var(--paper);stroke:var(--line);stroke-width:1.5}.arch .dp{fill:var(--acc-soft);stroke:var(--acc)}.arch .cp{fill:var(--teal-soft);stroke:var(--teal)}
.arch text{fill:var(--ink);font:14px "IBM Plex Sans","Noto Sans SC",sans-serif}.arch .t{font-weight:700;font-size:15px}.arch .m{fill:var(--mute);font-size:13px}
.arch .ln{stroke:var(--mute);stroke-width:1.6;fill:none;marker-end:url(#ah)}.arch .dash{stroke-dasharray:5 5}
.man{display:grid;grid-template-columns:1fr 1.25fr;gap:28px;align-items:start}
pre{margin:0;background:var(--code);color:var(--codefg);border-radius:14px;padding:20px;font:14px/1.6 "IBM Plex Mono",ui-monospace,monospace;overflow-x:auto}
.pr{display:grid;grid-template-columns:repeat(auto-fit,minmax(190px,1fr));gap:16px}
.pr .card h3{margin:0 0 6px;font-size:17px}.pr .card p{margin:0;font-size:15px;color:var(--mute)}
.tiers{width:100%;border-collapse:collapse;font-size:15px}.tiers th,.tiers td{padding:12px 16px;border-bottom:1px solid var(--line);text-align:left}.tiers th{background:var(--teal-soft)}.tiers tr:last-child td{border-bottom:0;color:var(--mute)}
.rm{list-style:none;padding:0;margin:0;display:grid;gap:10px}.rm li{background:var(--paper);border:1px solid var(--line);border-radius:12px;padding:12px 16px}
.rm li::before{content:"○";color:var(--acc);margin-right:10px}
.join{text-align:center}.join .sub{margin-inline:auto}
footer{padding-block:28px 40px;color:var(--mute);font-size:14px;text-align:center;border-top:1px solid var(--line)}
@media (max-width:820px){header.hero,.vs,.man{grid-template-columns:1fr}.hero-art{display:none}.cols,.flow{grid-template-columns:1fr}.col{min-height:0}
.step,.step:first-child,.step:last-child{border-radius:12px;margin:0 0 8px}.cat{grid-template-columns:1fr}.cat .arr{transform:rotate(90deg)}nav .links a.hide-sm{display:none}}
"""

def esc(s): return html.escape(s, quote=False)

def arch(t):
    d = "".join(f'<rect class="box" x="{300+i*0}" y="{70+i*52}" width="170" height="40" rx="8"/><text x="{385}" y="{95+i*52}" text-anchor="middle">{esc(n)}</text>' for i,n in enumerate(t["a_d"]))
    p = "".join(f'<rect class="box" x="560" y="{60+i*46}" width="190" height="36" rx="8"/><text x="655" y="{83+i*46}" text-anchor="middle">{esc(n)}</text>' for i,n in enumerate(t["a_p"]))
    c = "".join(f'<rect class="box" x="20" y="{90+i*70}" width="170" height="48" rx="8"/><text x="105" y="{119+i*70}" text-anchor="middle">{esc(n)}</text>' for i,n in enumerate([t["a_c1"],t["a_c2"],t["a_c3"]]))
    return f'''<svg viewBox="0 0 900 380" role="img" aria-label="{esc(t["arch_h"])}">
<defs><marker id="ah" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0L10 5L0 10z" fill="currentColor" style="fill:var(--mute)"/></marker></defs>
<text class="t" x="105" y="70" text-anchor="middle">{esc(t["a_clients"])}</text>{c}
<rect class="dp" x="285" y="34" width="200" height="270" rx="14"/><text class="t" x="385" y="58" text-anchor="middle">{esc(t["a_dp"])}</text>{d}
<rect class="cp" x="545" y="20" width="220" height="300" rx="14"/><text class="t" x="655" y="44" text-anchor="middle">{esc(t["a_cp"])}</text>{p}
<path class="ln" d="M190 114 L283 140"/><path class="ln" d="M190 184 L283 184"/><path class="ln" d="M190 254 C 360 360, 520 360, 600 322"/>
<path class="ln" d="M487 170 L543 170"/>
<rect class="box" x="790" y="40" width="100" height="70" rx="10"/><text x="840" y="70" text-anchor="middle" class="m">{esc(t["a_idp"][0])}</text><text x="840" y="88" text-anchor="middle" class="m">{esc(t["a_idp"][1])}</text>
<rect class="box" x="790" y="230" width="100" height="70" rx="10"/><text x="840" y="260" text-anchor="middle" class="m">{esc(t["a_v"][0])}</text><text x="840" y="278" text-anchor="middle" class="m">{esc(t["a_v"][1])}</text>
<path class="ln dash" d="M790 80 L767 80"/><path class="ln" d="M385 304 C 385 360, 700 360, 820 302"/>
</svg>'''

def page(t):
    cols = "".join(
        f'<div class="col{" mid" if i==2 else ""}{" plan" if i==4 else ""}">{"<span class=tag>"+esc(t["planned"])+"</span>" if i==4 else ""}<h3>{esc(a)}</h3><div class="ex">{esc(b)}</div><div class="how">{esc(c)}</div><span class="unit">{esc(u)}</span></div>'
        for i,(a,b,c,u) in enumerate(t["cols"]))
    flow = "".join(f'<div class="step"><h3>{esc(a)}</h3><p>{esc(b)}</p></div>' for a,b in t["flow"])
    pr = "".join(f'<div class="card"><h3>{esc(a)}</h3><p>{esc(b)}</p></div>' for a,b in t["pr"])
    li = lambda xs: "".join(f"<li>{esc(x)}</li>" for x in xs)
    docs = f'{GH}/blob/main/docs/'
    return f'''<!doctype html>
<html lang="{t["lang"]}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{esc(t["title"])}</title><meta name="description" content="{esc(t["desc"])}">
<meta property="og:title" content="{esc(t["title"])}"><meta property="og:description" content="{esc(t["desc"])}">
<link rel="icon" href="data:image/svg+xml,{LOGO.replace('"',"'").replace('#','%23').replace(chr(10),'')}">
<link rel="preconnect" href="https://fonts.googleapis.com"><link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link href="https://fonts.googleapis.com/css2?family=Fraunces:opsz,wght@9..144,600;9..144,700&family=IBM+Plex+Sans:wght@400;600;700&family=IBM+Plex+Mono&display=swap" rel="stylesheet">
<style>{CSS}</style></head><body>
<div class="wrap">
<nav><a class="brand serif" href="./">{LOGO}Portico</a><div class="links"><a class="hide-sm" href="#arch">{esc(t["arch_h"])}</a><a class="hide-sm" href="#roadmap">{esc(t["rm_h"])}</a><a href="{t["other_href"]}">{t["other"]}</a><a href="{GH}">GitHub</a></div></nav>
<header class="hero"><div><span class="pill">{esc(t["status"])}</span><h1 class="serif">{esc(t["h1"])}</h1><p class="lead">{esc(t["lead"])}</p>
<a class="btn primary" href="{GH}">{esc(t["cta1"])}</a><a class="btn ghost" href="{docs}architecture.md">{esc(t["cta2"])}</a></div>
<div class="hero-art">{LOGO}</div></header>
<section><div class="vs"><div class="card before"><h3>{esc(t["today_h"])}</h3><ul>{li(t["today"])}</ul></div><div class="card after"><h3>{esc(t["with_h"])}</h3><ul>{li(t["with_"])}</ul></div></div></section>
<section><h2 class="serif">{esc(t["cols_h"])}</h2><p class="sub">{esc(t["cols_lead"])}</p>
<div class="portico"><div class="pediment"></div><div class="entab"></div><div class="cols">{cols}</div><div class="stylo"></div></div></section>
<section><h2 class="serif">{esc(t["cat_h"])}</h2><p class="sub">{esc(t["cat_lead"])}</p>
<div class="cat"><div class="card"><div class="k">{esc(t["cat_user"])}</div><code>{esc(t["cat_user_v"])}</code></div><div class="arr">→</div>
<div class="card" style="border-color:var(--acc)"><div class="k">{esc(t["cat_gw"])}</div><b>{esc(t["cat_gw_v"])}</b></div><div class="arr">→</div>
<div class="vend"><span>Tavily</span><span>Exa</span><span>Bocha</span></div></div></section>
<section><h2 class="serif">{esc(t["flow_h"])}</h2><div class="flow" style="margin-top:28px">{flow}</div></section>
<section id="arch"><h2 class="serif">{esc(t["arch_h"])}</h2><p class="sub">{esc(t["arch_lead"])}</p><div class="arch card">{arch(t)}</div></section>
<section><div class="man"><div><h2 class="serif">{esc(t["man_h"])}</h2><p class="sub">{esc(t["man_lead"])}</p><a class="btn ghost" href="{docs}plugin-manifest.md">{esc(t["man_more"])} →</a></div><pre>{esc(MANIFEST)}</pre></div></section>
<section id="plugins"><h2 class="serif">{esc(t["tr_h"])}</h2><p class="sub">{esc(t["tr_lead"])}</p>
<div class="tw card" style="padding:0;overflow-x:auto"><table class="tiers"><tr>{"".join(f"<th>{esc(c)}</th>" for c in t["tr_cols"])}</tr>{"".join("<tr>"+"".join(f"<td>{esc(x)}</td>" for x in row)+"</tr>" for row in t["tr"])}</table></div>
<p style="margin-top:18px"><a class="btn ghost" href="{docs}plugin-model.md">{esc(t["tr_more"])} →</a></p></section>
<section><h2 class="serif">{esc(t["pr_h"])}</h2><div class="pr" style="margin-top:24px">{pr}</div></section>
<section id="roadmap"><h2 class="serif">{esc(t["rm_h"])}</h2><ul class="rm" style="margin-top:24px">{li(t["rm"])}</ul></section>
<section class="join"><h2 class="serif">{esc(t["join_h"])}</h2><p class="sub">{esc(t["join"])}</p><a class="btn primary" href="{GH}/issues/new?template=use-case.yml">{esc(t["join_cta"])}</a><a class="btn ghost" href="{GH}/discussions">{esc(t["join_cta2"])}</a><a class="btn ghost" href="{GH}/tree/main/plugins">{esc(t["join_cta3"])}</a></section>
</div><footer>{esc(t["foot"])} · {esc(t["foot_ack_txt"])} · <a href="{GH}/blob/main/ACKNOWLEDGMENTS.md">{esc(t["foot_ack"])}</a></footer></body></html>'''

(REPO/"docs").mkdir(exist_ok=True); (REPO/"docs/zh").mkdir(exist_ok=True)
(REPO/"docs/index.html").write_text(page(T["en"]))
(REPO/"docs/zh/index.html").write_text(page(T["zh"]))
print("ok")
