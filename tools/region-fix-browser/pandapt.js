// Panda region fix - PT-Forward logic (v2 multiline)
const WORD2VAL = {
  "中国大陆":"7","大陆":"7","中国":"7","内地":"7","CN":"7","中国香港":"2",
  "香港":"2","HK":"2","中国台湾":"2","台湾":"2","TW":"2","中国澳门":"2",
  "澳门":"2","MO":"2","美国":"1","USA":"1","US":"1","英国":"1",
  "UK":"1","GB":"1","英国/英国":"1","日本":"3","JPN":"3","JP":"3",
  "韩国":"4","KOR":"4","KR":"4","印度":"9","IND":"9","印度 india":"9",
  "印度 Indian":"9","泰国":"8","THA":"8","俄罗斯":"1","俄国":"1","RU":"1",
  "苏联":"1","德国":"1","DE":"1","西德":"1","东德":"1","法国":"1",
  "FR":"1","法国 France":"1","意大利":"1","IT":"1","西班牙":"1","ES":"1",
  "加拿大":"1","CA":"1","加拿大 Canada":"1","澳大利亚":"1","澳洲":"1","AU":"1",
  "澳大利亚 Australia":"1","新西兰":"1","NZ":"1","新加坡":"8","SG":"8","新加坡 Singapore":"8",
  "马来西亚":"8","MY":"8","瑞典":"1","SE":"1","丹麦":"6","DK":"6",
  "巴西":"6","BR":"6","越南":"8","VN":"8","菲律宾":"8","PH":"8",
  "印度尼西亚":"8","印尼":"8","ID":"8","印度尼西亚 Indonesia":"8","Indonesia":"8","欧洲":"1",
  "欧美":"1","EU":"1","比利时":"1","BE":"1","荷兰":"1","NL":"1",
  "爱尔兰":"1","IE":"1","瑞士":"1","CH":"1","瑞士  Switzerland":"1","瑞士 Switzerland":"1",
  "匈牙利":"1","HU":"1","挪威":"1","NO":"1","卢森堡":"1","LU":"1",
  "奥地利":"1","AT":"1","捷克":"1","CZ":"1","捷克斯洛伐克":"1","捷克共和国":"1",
  "土耳其":"1","TR":"1","波兰":"1","PL":"1","马耳他":"1","MT":"1",
  "芬兰":"1","FI":"1","保加利亚":"1","BG":"1","冰岛":"1","IS":"1",
  "希腊":"1","GR":"1","葡萄牙":"1","PT":"1","罗马尼亚":"1","RO":"1",
  "克罗地亚":"1","HR":"1","塞尔维亚":"1","RS":"1","南斯拉夫":"1","立陶宛":"1",
  "LT":"1","哥斯达黎加":"6","CR":"6","摩纳哥":"1","MC":"1","列支敦士登":"1",
  "LI":"1","北马其顿":"1","MK":"1","乌拉圭":"6","UY":"6","拉脱维亚":"1",
  "LV":"1","塞浦路斯":"1","CY":"1","斯洛伐克":"1","SK":"1","爱沙尼亚":"1",
  "EE":"1","乌克兰":"1","UA":"1","斯洛文尼亚":"1","SI":"1","约旦":"6",
  "JO":"6","波多黎各":"6","PR":"6","柬埔寨":"8","KH":"8","白俄罗斯":"6",
  "BY":"6","牙买加":"6","Jamaica":"6","JM":"6","马拉维":"6","MW":"6",
  "开曼群岛":"6","KY":"6","多米尼加":"6","DO":"6","黎巴嫩":"6","LB":"6",
  "纳米比亚":"6","NA":"6","尼日利亚":"6","NG":"6","伊拉克":"6","IQ":"6",
  "苏丹":"6","SD":"6","伊朗":"6","IR":"6","南非":"6","ZA":"6",
  "摩洛哥":"6","MA":"6","阿联酋":"6","AE":"6","智利":"6","CL":"6",
  "格鲁吉亚":"6","GE":"6","埃及":"6","EG":"6","沙特阿拉伯":"6","SA":"6",
  "古巴":"6","CU":"6","以色列":"6","IL":"6","巴基斯坦":"6","PK":"6",
  "阿尔及利亚":"6","DZ":"6","斯威士兰":"6","SZ":"6","肯尼亚":"6","KE":"6",
  "科威特":"6","KW":"6","缅甸":"8","MM":"8","哈萨克斯坦":"6","KZ":"6",
  "突尼斯":"6","TN":"6","蒙古":"6","MN":"6","墨西哥":"6","墨西哥 Mexico":"6",
  "MX":"6","哥伦比亚":"6","CO":"6","阿根廷":"6","AR":"6","秘鲁":"6",
  "PE":"6","委内瑞拉":"6","VE":"6","玻利维亚":"6","BO":"6","其他":"6",
  "其它":"6","Other":"6","OT":"6","china":"7","mainland china":"7","united states":"1",
  "united states of america":"1","usa":"1","us":"1","america":"1","united kingdom":"1","uk":"1",
  "great britain":"1","britain":"1","england":"1","france":"1","germany":"1","west germany":"1",
  "east germany":"1","italy":"1","spain":"1","canada":"1","australia":"1","russia":"1",
  "soviet union":"1","new zealand":"1","sweden":"1","netherlands":"1","denmark":"1","norway":"1",
  "finland":"1","belgium":"1","switzerland":"1","austria":"1","ireland":"1","poland":"1",
  "portugal":"1","greece":"1","turkey":"1","hungary":"1","czech republic":"1","czechoslovakia":"1",
  "iceland":"1","ukraine":"1","romania":"1","bulgaria":"1","croatia":"1","serbia":"1",
  "yugoslavia":"1","luxembourg":"1","malta":"1","monaco":"1","liechtenstein":"1","north macedonia":"1",
  "latvia":"1","lithuania":"1","estonia":"1","cyprus":"1","slovakia":"1","slovenia":"1",
  "hong kong":"2","macau":"2","macao":"2","taiwan":"2","japan":"3","south korea":"4",
  "korea":"4","republic of korea":"4","india":"9","thailand":"8","vietnam":"8","philippines":"8",
  "malaysia":"8","singapore":"8","indonesia":"8","myanmar":"8","burma":"8","cambodia":"8",
  "mexico":"6","argentina":"6","brazil":"6","iran":"6","egypt":"6","south africa":"6",
  "united arab emirates":"6","israel":"6","turkey europe":"1"
};

(async () => {
  const valName = {"7":"CHN","1":"EU/US","2":"HK/MAC/TW","3":"JPN","4":"KOR","9":"IND","8":"SEA","6":"Other"};
  const expectOf = (origin) => {
    for (const w of origin.split(/[\/、，,；;|]/)) {
      const t = w.trim();
      const key = /^[A-Za-z\s\.]+$/.test(t) ? t.toLowerCase() : t;
      if (key && WORD2VAL[key] !== undefined) return WORD2VAL[key];
    }
    return '6';
  };

  console.log('collect ids...');
  const seen = new Set();
  for (let page = 0; page <= 21; page++) {
    const url = page === 0
      ? 'getusertorrentlistajax.php?userid=100226&type=uploaded'
      : `getusertorrentlistajax.php?page=${page}&userid=100226&type=uploaded`;
    const html = await (await fetch(url)).text();
    let found = 0;
    for (const m of html.matchAll(/details\.php\?id=(\d+)/g)) {
      const id = parseInt(m[1]);
      if (id && !seen.has(id)) { seen.add(id); found++; }
    }
    if (page > 0 && found === 0) break;
    await new Promise(r => setTimeout(r, 300));
  }
  console.log(`total ${seen.size}, check+fix (~${Math.round(seen.size * 0.8 / 60)} min)...`);

  let fixed = 0, ok = 0, locked = 0, noOrigin = 0, failed = 0;
  const fixedList = [], failedIds = [];
  let i = 0;

  for (const id of seen) {
    try {
      const resp = await fetch(`edit.php?id=${id}`);
      const html = await resp.text();
      if (!html.includes('source_sel')) { locked++; i++; continue; }

      const block = html.match(/<select name="source_sel\[4\]"[^>]*>([\s\S]*?)<\/select>/);
      let cur = '';
      if (block) {
        const sel = block[1].match(/<option value="(\d+)"[^>]*selected[^>]*>/);
        cur = sel ? sel[1] : '';
      }

      const oM = html.match(/◎产[\s　]*地[\s　]*([^\n<]+)/);
      const origin = oM ? oM[1].replace(/<br\s*\/?>/gi, '').trim() : '';
      if (!origin) { noOrigin++; i++; continue; }

      const expect = expectOf(origin);
      if (cur === expect) { ok++; i++; continue; }

      const doc = new DOMParser().parseFromString(html, 'text/html');
      const form = doc.querySelector('form[name="edittorrent"]');
      if (!form) { failed++; failedIds.push(id); i++; continue; }
      const formData = new FormData();
      form.querySelectorAll('input, select, textarea').forEach(el => {
        if (!el.name || el.type === 'file') return;
        if (el.type === 'checkbox' || el.type === 'radio') {
          if (el.checked) formData.append(el.name, el.value);
        } else {
          formData.append(el.name, el.value);
        }
      });
      formData.set('source_sel[4]', String(expect));
      const post = await fetch('takeedit.php', { method: 'POST', body: formData });
      if (post.ok) {
        fixed++;
        fixedList.push({ id, from: valName[cur] || cur, to: valName[expect], origin });
      } else {
        failed++; failedIds.push(id);
      }
    } catch (e) { failed++; failedIds.push(id); }

    if (++i % 100 === 0) {
      console.log(`progress: ${i}/${seen.size} | fixed:${fixed} ok:${ok} locked:${locked} noOrigin:${noOrigin} fail:${failed}`);
    }
    await new Promise(r => setTimeout(r, 700));
  }

  console.log(`\n========== done ==========`);
  console.log(`ok: ${ok} | FIXED: ${fixed} | locked: ${locked} | noOrigin: ${noOrigin} | fail: ${failed}`);
  if (fixedList.length) {
    console.table(fixedList.slice(0, 50));
    console.log(JSON.stringify(fixedList));
  }
  if (failedIds.length) console.log('failed IDs:', failedIds);
})();
