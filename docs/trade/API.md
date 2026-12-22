# 隔离模拟交易 API

基础路径：`/api/v1/commerce/simulation`。以下仅列出已实现接口。沿用 MLC 的请求签名、JWT、API Guard 和响应协商；新端请求 `Accept: application/vnd.mlc.v2+json`，读取 `data`、`code`、`error`、`trace_id`。没有通过独立部署及同库登记验证时，路由不注册。货币在界面标记为模拟人民币，金额单位为分；响应中的金额、版本和业务 ID 使用十进制字符串或业务 ID 字符串。

| 方法与路径 | 输入 | 结果与边界 |
| --- | --- | --- |
| `GET /capabilities` | 无 | `simulation`、`acceptNew`。后者关闭时保留已承诺业务的查询及恢复。 |
| `POST /bank/card/activate` | `{}` | `cardId`、`last4`、`balanceMinor`、`policyVersion`、`frozen`。每用户只有一张卡和一次初始发放；原样重试得到原卡。 |
| `GET /bank/card` | 无 | 本人卡及余额；未开卡返回 404。 |
| `GET /bank/card/entries` | `cardId`、可选 `cursor` | 本人一侧账本流水，最多 20 条；对手账户不出现在响应中。 |
| `GET /bank/pin` | 无 | 本人 `enrolled` 与 `version`，没有 PIN 或摘要。 |
| `POST /bank/pin/enroll`、`POST /bank/pin/reset` | `currentPassword`、`mfaCode`、`newPin` | 复核登录凭证，消费本人 MFA，设置六位模拟 PIN。重置推进版本，使旧挑战失效。 |
| `POST /payments/challenges` | `paymentId`、`cardId` | 本人授权挑战，绑定会话、金额、币种、订单和 PIN 版本；120 秒内使用，且不晚于付款截止。 |

旧 Commerce、M 币和钱包 API 保留原签名与响应语义。PIN 和动态码只出现在有界请求正文，不能写日志、URL 或持久化请求摘要。错误码增量见 [`../error-codes.v3.delta.json`](../error-codes.v3.delta.json)。
