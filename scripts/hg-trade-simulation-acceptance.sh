#!/usr/bin/env bash
# WHAT: 使用 Bash 执行本机模拟交易验收；HOW: 通过 env 定位解释器；WHY: 兼容 macOS 与 Linux。

# WHAT: 拒绝空变量和被隐藏的命令故障；HOW: 启用退出、未定义变量及管道失败规则；WHY: 写入夹具失败时不能继续报通过。
set -euo pipefail

# WHAT: 校验用户已明确选择独占写入环境；HOW: 同时检查 debug、授权开关和独立配置目录；WHY: 避免默认连到日常库。
if [[ ${SERVER_ENV:-} != debug || ${MLC_COMMERCE_INTEGRATION:-} != 1 || ${MLC_COMMERCE_TEST_CONFIG_DIR:-} != /* || ! -d ${MLC_COMMERCE_TEST_CONFIG_DIR:-} ]]; then
    # WHAT: 明示缺失的试验前提；HOW: 向标准错误输出固定提示；WHY: 不打印实际环境内容或凭证。
    printf '%s\n' '需要 SERVER_ENV=debug、MLC_COMMERCE_INTEGRATION=1 和独占配置目录的绝对路径。' >&2
    # WHAT: 拒绝写入；HOW: 返回约定的参数错误码；WHY: 未获明确选择时不生成业务数据。
    exit 2
    # WHAT: 结束环境门禁；HOW: 闭合前置条件分支；WHY: 只有前提齐全才进入下一项核对。
fi

# WHAT: 定位 Go 项目根；HOW: 由脚本路径的父目录进入仓库；WHY: 保证包路径与 Go module 解析一致。
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
# WHAT: 建立仅本次使用的测试输出记录；HOW: 在系统临时目录创建唯一文件；WHY: 检查缓存或跳过结果而不产生仓库文件。
report=$(mktemp "${TMPDIR:-/tmp}/hg-trade-acceptance.XXXXXX")
# WHAT: 自动清理输出记录；HOW: 退出时只删除本次 mktemp 返回的文件；WHY: 重跑和失败都不残留临时产物。
trap 'rm -f -- "$report"' EXIT

# WHAT: 执行定向用例并检查实际运行情况；HOW: 用函数接收 Go 测试参数；WHY: 两个包按顺序复用同一个隔离数据库。
run_suite() {
    # WHAT: 运行生产入口下的测试；HOW: 传入阶段参数并同步写临时结果；WHY: 逐条显示真实结果且管道保留 Go 退出状态。
    go test -tags production -count=1 -v "$@" | tee "$report"
    # WHAT: 拒绝依赖缺失导致的跳过；HOW: 检查是否有实际开始及跳过的 Go 用例；WHY: 不用框架的零退出码替代真实验收。
    if ! grep -q '^=== RUN' "$report" || grep -Eq '^[[:space:]]*--- SKIP:' "$report"; then
        # WHAT: 指出证据不齐；HOW: 用固定错误提示记录；WHY: 引导复核前置配置而不暴露密钥。
        printf '%s\n' '有验收用例未运行，结果不通过。' >&2
        # WHAT: 将缺失证据传给调用方；HOW: 返回非零状态；WHY: 发布门禁需要识别跳过。
        return 1
        # WHAT: 结束运行情况判断；HOW: 收束测试结果分支；WHY: 正常执行且无跳过时才算通过。
    fi
    # WHAT: 结束用例运行入口；HOW: 闭合函数体；WHY: 后续调用共享同一结果规则。
}

# WHAT: 校验隔离 Redis 地址输入；HOW: 要求显式提供测试端点；WHY: 两种运行模式都执行真实付款保护。
: "${MLC_COMMERCE_TEST_REDIS_ADDR:?需要回环地址上的独占 Redis}"
# WHAT: 选择验收还是压测；HOW: 只识别显式传入的模式；WHY: 无模式时不会默认生成大量流量。
case ${1:-} in
    # WHAT: 运行正确性和浏览器套件；HOW: 匹配 acceptance 参数；WHY: 验证交易闭环及停新演练。
    acceptance)
        # WHAT: 要求真实事件与浏览器前置参数；HOW: 校验回环 Kafka、Centrifugo 和同签名材料的构建输入；WHY: 不能把部分链路当完整验收。
        : "${MLC_COMMERCE_TEST_KAFKA_ADDR:?需要独占 Kafka}" "${MLC_COMMERCE_TEST_CENTRIFUGO_ADDR:?需要独占 Centrifugo}" "${CENTRIFUGO_HTTP_API_KEY:?需注入隔离网关凭据}" "${CENTRIFUGO_CLIENT_TOKEN_HMAC_SECRET_KEY:?需注入隔离网关凭据}" "${MLC_SIM_TRADE_BROWSER_TEST:?需要已授权的 React 浏览器用例路径}" "${MLC_SIM_TRADE_BROWSER_BUILD:?需要隔离预发布构建目录}" "${VITE_SIGN_SECRET:?需注入与该构建一致的隔离签名材料}"
        # WHAT: 执行事务、角色、故障恢复及旧渠道回归；HOW: 以 race 标签串行运行真实 Commerce 用例；WHY: 覆盖资金、库存和事件幂等的关键分支。
        run_suite -race -timeout=170s -run '^TestHG(Sim(TradeRepository|BankActivation|QuoteReplayCancel|CreateSameRequestConcurrency|InventoryConcurrency|BuyerOrderPages|PINFailures|PaymentAtomic|FulfillmentAndTracking|ReceiptAndSettlement|RefundAndSettlement|BankSeparateApproval|ReconcileHoldsAndResumes|ProjectionKafka)MySQL|Sim(PINRateRedis|ChallengeBinding|LogisticsSignature)|CommerceDebugLifecycle|FormalCheckoutMySQL)$' ./internal/modules/commerce
        # WHAT: 执行真实浏览器、签名物流和停新验收；HOW: 单独运行生产 Commerce 模块测试包；WHY: 与前一个包分时使用部署登记及隔离数据。
        run_suite -race -timeout=110s -run '^TestHGSim(Buyer|Staff)BrowserHTTPMySQL$' ./internal/modules/commerce/module
        # WHAT: 结束正确性模式；HOW: 终结当前 case 分支；WHY: 不自动追加容量负载。
        ;;
    # WHAT: 运行单机容量采样；HOW: 匹配 capacity 参数；WHY: 将测时与带 race 的正确性测试分离。
    capacity)
        # WHAT: 启用本次有界的数据生成和热 SKU 运行；HOW: 仅对子命令打开额外压测开关；WHY: 其他测试不会自动创建容量样本。
        MLC_SIM_TRADE_CAPACITY=1 run_suite -timeout=110s -run '^TestHGSim(CapacityBaselineMySQL|InventoryConcurrencyMySQL)$' ./internal/modules/commerce
        # WHAT: 结束容量模式；HOW: 终结当前 case 分支；WHY: 输出仅含隔离实例的采样。
        ;;
    # WHAT: 阻止未知或空模式；HOW: 捕获不匹配的参数；WHY: 参数拼写错误时保持只读。
    *)
        # WHAT: 提示可用模式；HOW: 将固定用法输出到标准错误；WHY: 不泄露测试环境变量。
        printf '%s\n' '用法：bash scripts/hg-trade-simulation-acceptance.sh acceptance|capacity' >&2
        # WHAT: 标记参数无效；HOW: 返回退出码 2；WHY: 调用者能区分用法错误和实际用例失败。
        exit 2
        # WHAT: 结束拒绝分支；HOW: 终结默认 case 匹配；WHY: 所有模式都有明确处理。
        ;;
        # WHAT: 结束模式分派；HOW: 闭合 case 语句；WHY: 不执行未声明的后续操作。
esac
