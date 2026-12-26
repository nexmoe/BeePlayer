package library

import "strings"

// Common Han characters used in media titles. Unmapped text stays searchable
// in its original script. This compact table uses one reading per character.
var pinyin = func() map[rune]string {
	const readings = `
a 啊 阿
ai 爱 艾
an 安 暗 岸
ang 昂
ao 奥 傲 澳
bai 白 百 败
ban 半 版 伴 班
bao 宝 报 暴 保 爆
bei 北 贝 被 悲 背
bi 笔 比 必 碧
bian 边 变 编
bing 冰 兵 病
bu 不 部 步 布
cai 菜 才 彩 蔡 财
can 残
cao 草 曹
cang 藏 苍
ce 侧
cha 查 茶
chan 禅 产
chang 长 常 场 唱
chao 超 朝 潮
che 车
chen 陈 晨 尘 沉
cheng 成 城 程 诚
chi 赤 池 吃 痴
chong 虫 充
chu 出 初 楚 处
chuan 川 船 传
chun 春 纯
ci 此 刺 词 次
cong 从
cuo 错
da 大 打 达
dai 代 带 袋
dan 但 弹 丹 单
dao 道 刀 到 岛 盗
de 的 德 得
deng 灯 等
di 地 帝 第 弟 敌
dian 电 点 店 典
dong 东 动 冬 洞
dou 斗 豆
du 独 度 毒 都
duan 段 断 短
dui 队 对
dun 盾
duo 多 夺 朵
e 恶 鹅
er 二 儿 耳
fa 法 发
fan 反 饭 凡 翻
fang 方 房 放 芳
fei 飞 非 菲 废
fen 分 芬 粉
feng 风 峰 封 疯 凤
fu 福 夫 父 复 府 伏 富
gan 感 干 甘
gao 高 告
ge 歌 各 哥 格 个 革
gen 根
geng 更
gong 工 公 宫 共 功 攻
gou 狗 够
gu 古 孤 故 谷 骨 顾
guan 关 官 管 馆 观
guang 光 广
gui 鬼 龟 贵 归 轨
guo 国 过 果 锅
ha 哈
hai 海 害 还 孩
han 寒 汉 韩
hao 好 号 浩
he 和 河 合 鹤
hei 黑
hen 很
hong 红 洪 虹
hou 后 猴 候
hu 湖 虎 胡 狐 护
hua 花 华 画 话 化
huai 坏
huan 欢 环 幻 换
huang 黄 皇 荒
hui 回 会 灰 毁
hun 魂 婚 混
huo 火 活 或 霍
ji 机 记 级 集 极 季 纪 鸡
jia 家 甲 假 加 佳
jian 见 剑 间 简 建 监
jiang 江 将 姜
jiao 角 交 教 叫 脚
jie 界 节 姐 戒 解 街 杰
jin 金 今 进 禁 近
jing 京 惊 静 精 景 经 镜 境
jiu 九 酒 旧 救 久
ju 剧 巨 局
juan 卷
jue 觉 绝 决 爵
jun 军 君 骏 俊
ka 卡
kai 开 凯
kan 看
ke 可 客 科 刻 柯 克
kong 空 恐 孔
kou 口
ku 苦 酷
kuai 快
kuang 狂 矿
lai 来
lan 蓝 兰 烂 岚
lang 狼 浪 郎
lao 老 劳
le 乐 了
lei 雷 泪
leng 冷
li 李 力 里 理 离 立 历 丽 利 黎 礼
lian 连 恋 链 联 莲 脸
liang 两 亮 良 梁 凉
lie 烈 猎 裂
lin 林 临
ling 灵 零 岭 令 铃
liu 六 流 刘 柳 留
long 龙 隆
lou 楼
lu 路 鹿 露 陆 鲁
lv 绿 旅 律 吕
luan 乱
lun 论 轮 伦
luo 洛 落 罗 络
ma 马 玛 妈
mai 麦 买 卖
man 慢 漫 满
mao 猫 毛 帽
mei 美 梅 妹 每 没
men 门 们
meng 梦 猛 蒙
mi 米 密 秘 迷 蜜
mian 面 眠
miao 妙 苗
min 民
ming 明 名 命 鸣
mo 魔 末 莫 墨 默
mu 木 母 目 幕 暮
na 那 哪 纳
nan 南 男 难
nao 脑
nei 内
ni 你 妮 泥 逆
nian 年 念
niao 鸟
niu 牛
nong 农
nv 女
ou 欧 偶
pa 怕
pan 盘 潘 判
pao 跑 炮
pei 佩 配
peng 朋 彭
pian 片 篇
ping 平 苹 评 瓶
po 破
qi 七 奇 起 气 齐 骑 期 器 崎
qian 千 前 钱 浅 倩 乾
qiang 强 枪 墙
qiao 桥 乔 巧
qin 秦 琴 亲
qing 青 清 情 晴 请
qiu 秋 球 求
qu 去 曲 区
quan 全 权 拳 泉
ran 然 燃
ren 人 仁 任 认
ri 日
rong 荣 容 蓉
rou 肉 柔
ru 如 入
san 三 散
se 色
sha 沙 杀 傻
shan 山 闪 善
shang 上 商 伤
shao 少 烧
she 社 蛇 射
shen 神 深 身 什 沈
sheng 生 声 胜 圣
shi 十 时 世 是 史 师 市 失 实 石 食 事 士 试 诗 狮
shou 手 首 守 兽
shu 书 树 数 术 鼠
shui 水 谁 睡
shun 顺
si 四 死 丝 司 思
song 宋 松 送
su 素 苏 速
sui 随 岁
sun 孙
ta 他 她 它 塔
tai 太 台 泰 态
tan 探 谈
tang 唐 糖 堂
tao 桃 逃 陶
te 特
teng 腾
ti 体 替
tian 天 田 甜
tiao 条 跳
tie 铁
tong 同 童 通 铜
tou 头 偷
tu 土 图 徒
tuan 团
tui 退
tuo 脱 拓 托
wai 外
wan 万 晚 玩 湾 完
wang 王 网 往 望 忘
wei 为 未 微 卫 伟 位 维 魏
wen 文 问 温
wo 我
wu 五 无 武 雾 屋 物 舞 吴
xi 西 喜 戏 希 系 习 吸 细
xia 下 夏 侠 霞
xian 仙 先 现 线 县 险 鲜
xiang 香 想 象 相 乡 向
xiao 小 笑 校 晓
xie 谢 写 鞋 邪
xin 新 心 信
xing 星 行 形 型 姓
xiong 熊 兄 雄
xiu 秀 修 休
xu 徐 许 虚 续
xuan 旋 玄 悬 选
xue 雪 学 血
ya 亚 呀 鸭 牙
yan 眼 烟 言 岩 演 燕
yang 杨 阳 洋 羊
yao 妖 摇 药 要
ye 夜 野 页 叶
yi 一 以 已 易 异 医 衣 义 艺 亿 亦 意
yin 银 音 阴 隐 引
ying 影 英 营 应 樱
yong 永 勇 用
you 有 又 幽 游 友 优 右
yu 雨 鱼 羽 玉 宇 语 御 欲 余 狱
yuan 元 原 园 远 缘 源 院
yue 月 越 约
yun 云 运 晕
zai 在 再
zao 早 造
zhan 战 站 展
zhang 张 章 掌
zhao 赵 找 照
zhe 哲 这 折 者
zhen 真 侦 镇 震
zheng 正 争 郑
zhi 之 知 只 智 纸 制 志 至
zhong 中 重 钟 终 众
zhou 周 州 舟 咒
zhu 主 朱 竹 珠 猪 助
zhuang 庄 装
zhui 追
zi 子 字 自 紫
zong 总 宗
zou 走
zu 族 足 组
zui 最 罪
zuo 左 作 昨 坐
`
	out := make(map[rune]string)
	for _, line := range strings.Split(readings, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		for _, characters := range fields[1:] {
			for _, character := range characters {
				out[character] = fields[0]
			}
		}
	}
	return out
}()

var traditional = func() map[rune]rune {
	pairs := strings.Fields(`
愛爱 礙碍 奧奥 駿骏 闇暗 敗败 寶宝 報报 貝贝 筆笔 邊边 變变 編编 產产 長长 場场 車车 陳陈 塵尘 誠诚 衝冲 蟲虫 處处 傳传 純纯 詞词 從从 錯错 達达 帶带 彈弹 單单 島岛 盜盗 燈灯 敵敌 電电 點点 東东 動动 鬥斗 獨独 斷断 隊队 對对 奪夺 惡恶 鵝鹅 兒儿 發发 飯饭 風风 瘋疯 鳳凤 飛飞 廢废 復复 乾干 個个 宮宫 攻攻 購购 顧顾 關关 館馆 觀观 廣广 龜龟 貴贵 歸归 軌轨 國国 過过 鍋锅 還还 漢汉 韓韩 號号 鶴鹤 紅红 後后 護护 華华 畫画 話话 壞坏 歡欢 環环 換换 黃黄 會会 毀毁 渾浑 機机 記记 級级 極极 紀纪 雞鸡 夾夹 價价 劍剑 見见 間间 簡简 監监 將将 覺觉 傑杰 節节 進进 驚惊 靜静 經经 鏡镜 舊旧 劇剧 絕绝 決决 軍军 開开 課课 來来 藍蓝 蘭兰 爛烂 勞劳 樂乐 淚泪 裡里 離离 歷历 麗丽 禮礼 連连 戀恋 鏈链 聯联 臉脸 兩两 涼凉 獵猎 臨临 靈灵 嶺岭 鈴铃 劉刘 龍龙 樓楼 陸陆 魯鲁 綠绿 亂乱 羅罗 絡络 馬马 瑪玛 媽妈 麥麦 買买 賣卖 滿满 門门 們们 夢梦 祕秘 麵面 鳴鸣 難难 內内 鳥鸟 農农 歐欧 盤盘 蘋苹 評评 騎骑 氣气 齊齐 錢钱 淺浅 強强 槍枪 牆墙 橋桥 喬乔 親亲 請请 區区 權权 熱热 認认 榮荣 灑洒 殺杀 閃闪 傷伤 燒烧 聲声 勝胜 聖圣 時时 師师 實实 試试 詩诗 獅狮 獸兽 書书 樹树 數数 術术 誰谁 順顺 絲丝 蘇苏 隨随 歲岁 孫孙 臺台 檯台 態态 談谈 體体 條条 鐵铁 銅铜 頭头 圖图 團团 脫脱 萬万 灣湾 網网 為为 衛卫 偉伟 維维 問问 溫温 無无 霧雾 吳吴 戲戏 習习 細细 俠侠 現现 線线 縣县 險险 鮮鲜 鄉乡 曉晓 謝谢 寫写 續续 選选 懸悬 學学 亞亚 鴨鸭 煙烟 楊杨 陽阳 藥药 頁页 葉叶 醫医 衣衣 義义 藝艺 億亿 異异 銀银 陰阴 隱隐 營营 應应 櫻樱 遊游 優优 魚鱼 語语 獄狱 園园 遠远 緣缘 約约 雲云 運运 戰战 張张 趙赵 偵侦 鎮镇 爭争 鄭郑 論论 輪轮 倫伦 這这 紙纸 製制 鐘钟 終终 眾众 豬猪 莊庄 裝装 組组 總总
`)
	out := make(map[rune]rune, len(pairs))
	for _, pair := range pairs {
		r := []rune(pair)
		out[r[0]] = r[1]
	}
	return out
}()
