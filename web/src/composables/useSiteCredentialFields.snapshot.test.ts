import { describe, it, expect } from 'vitest'
import { ref, createApp, defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import { useSiteCredentialFields } from './useSiteCredentialFields'
import type { SiteFieldOverride } from '@/api/supported-sites'
import type { Site } from '@/api/types'

// §59.738 刀2: 106 站凭证字段集快照锚——seed（supported_sites.json）为信任源，
// oracle 由生成脚本（python 独立推导·与 composable 语义复刻）产出——快照 diff
// 意味着 seed override 变更或 composable 语义变更——需显式审视后更新快照。

const i18n = createI18n({ legacy: false, messages: { zh: {} } })

function withSetup<T>(composable: () => T): T {
  let result: T
  const app = createApp(defineComponent({
    setup() {
      result = composable()
      return () => h('div')
    },
  }))
  app.use(i18n)
  app.mount(document.createElement('div'))
  return result!
}

// override 键转 camel〔前端 getSiteFieldOverride 同款映射 :83-98〕
function ov(seed: Record<string, unknown>): SiteFieldOverride | undefined {
  return {
    showCookie: seed.show_cookie as boolean | undefined,
    showPasskey: seed.show_passkey as boolean | undefined,
    showApiKey: seed.show_apikey as boolean | undefined,
    showRssKey: seed.show_rsskey as boolean | undefined,
    showBearerToken: seed.show_bearer_token as boolean | undefined,
    showAuthKey: seed.show_auth_key as boolean | undefined,
    showAuthHash: seed.show_auth_hash as boolean | undefined,
    showUserId: seed.show_user_id as boolean | undefined,
  }
}

const sites: Array<{ domain: string; framework: string; authType: string; override?: Record<string, unknown>; expect: string[] }> = [
  { domain: "13city.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "1ptba.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "52pt.site", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "api.m-team.cc", framework: 'mteam', authType: 'apikey', override: undefined, expect: ["apiKey"] },
  { domain: "audiences.me", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "bilibili.download", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "cangbao.ge", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "carpt.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "cc.mypt.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "crabpt.vip", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "cspt.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "cyanbug.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "dicmusic.com", framework: 'gazelle', authType: 'cookie', override: undefined, expect: ["authKey", "cookie", "rssKey"] },
  { domain: "discfan.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "dstudio.me", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "dubhe.site", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "duckboobee.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "et8.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "greatposterwall.com", framework: 'gazelle', authType: 'cookie', override: {"show_cookie": true, "show_apikey": true}, expect: ["apiKey", "authKey", "cookie", "rssKey"] },
  { domain: "hdarea.club", framework: 'hdarea', authType: 'apikey', override: undefined, expect: ["apiKey"] },
  { domain: "hdbao.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "hdcity.city", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "hdfans.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "hdhome.org", framework: 'nexusphp', authType: 'cookie', override: {"show_passkey": false, "show_rsskey": true}, expect: ["cookie", "rssKey"] },
  { domain: "hdroute.org", framework: 'generic', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "hdsky.me", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "hdtime.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "hdvideo.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "hdwing.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "hhanclub.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "kufei.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "lemonhd.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "longpt.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "monikadesign.uk", framework: 'unit3d', authType: 'cookie', override: undefined, expect: ["cookie", "passkey", "rssKey"] },
  { domain: "mua.xloli.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "nanyangpt.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "njtupt.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "open.cd", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "ourbits.club", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "p.t-baozi.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pandapt.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "piggo.me", framework: 'piggo', authType: 'apikey', override: undefined, expect: ["apiKey"] },
  { domain: "playlet.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.0ff.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.aling.de", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.btschool.club", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.eastgame.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.gtkpw.xyz", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.hdclone.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.hdupt.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey", "uploadAuth"] },
  { domain: "pt.itzmx.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.keepfrds.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.lajidui.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.luckpt.de", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.muxuege.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.novahd.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.ptskit.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.sjtu.edu.cn", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.soulvoice.club", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.tey.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.tu88.men", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.xingyungept.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pt.yinghuapt.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "ptcafe.club", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "ptchdbits.co", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pterclub.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "ptfans.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "pthome.net", framework: 'nexusphp', authType: 'cookie', override: {"show_passkey": false, "show_rsskey": true}, expect: ["cookie", "rssKey"] },
  { domain: "ptlgs.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "ptsbao.club", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "ptzone.xyz", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "rousi.pro", framework: 'rousi', authType: 'apikey', override: {"show_passkey": false, "show_apikey": true}, expect: ["apiKey"] },
  { domain: "sbpt.link", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "sewerpt.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "springsunday.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "star-space.net", framework: 'generic', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "sunnypt.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "tjupt.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "totheglory.im", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "u2.dmhy.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "ubits.club", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "wintersakura.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.agsvpt.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.colapt.com", framework: 'cola', authType: 'apikey', override: {"show_cookie": true}, expect: ["apiKey", "cookie"] },
  { domain: "www.dragonhd.xyz", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.haidan.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.hdkyl.in", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.hitpt.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.htpt.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.hxpt.org", framework: 'hxpt', authType: 'apikey', override: undefined, expect: ["apiKey"] },
  { domain: "www.musopia.vip", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.okpt.net", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.oshen.win", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.pttime.org", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.qingwapt.com", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.tangpt.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.tokyo-manga.top", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "www.uhddolby.com", framework: 'nexusphp', authType: 'cookie', override: {"show_passkey": false, "show_rsskey": true}, expect: ["cookie", "rssKey"] },
  { domain: "www.yemapt.org", framework: 'yemapt', authType: 'apikey', override: {"show_cookie": true}, expect: ["apiKey", "cookie"] },
  { domain: "xdypt.vip", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "xingtan.one", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "xingwan.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "zeus.hamsters.space", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "zhuque.in", framework: 'tnode', authType: 'cookie', override: undefined, expect: ["cookie", "rssKey"] },
  { domain: "zmpt.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
  { domain: "zrpt.cc", framework: 'nexusphp', authType: 'cookie', override: undefined, expect: ["cookie", "passkey"] },
]

describe('useSiteCredentialFields §59.738 106 站快照', () => {
  it.each(sites)(`$domain 字段集快照`, (s) => {
    const f = withSetup(() =>
      useSiteCredentialFields(
        ref(s as never as Partial<Site>),
        ref(ov(s.override ?? {}) as never),
      ),
    )
    const got = [
      f.needsCookie.value && 'cookie',
      f.showPasskeyField.value && 'passkey',
      f.needsApiKey.value && 'apiKey',
      f.showRssKey.value && 'rssKey',
      f.showAuthKey.value && 'authKey',
      f.showBearerToken.value && 'bearerToken',
      f.showAuthHash.value && 'authHash',
      f.showUserId.value && 'userId',
      f.showUploadAuth.value && 'uploadAuth',
    ].filter(Boolean)
    expect(got.sort()).toEqual(s.expect)
  })
})