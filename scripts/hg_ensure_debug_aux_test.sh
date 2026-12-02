#!/bin/bash
# 模拟已占用的 8090，不启动真实 crawler、存储或其他依赖。
set -euo pipefail

HG_SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
HG_TEST_DIR="$(mktemp -d)"
trap 'rm -rf "${HG_TEST_DIR}"' EXIT
mkdir -p "${HG_TEST_DIR}/bin"

cat >"${HG_TEST_DIR}/bin/curl" <<'EOF'
#!/bin/bash
hg_write_out=""
while (( $# > 0 )); do
    if [[ "$1" == "-w" ]]; then
        hg_write_out="$2"
        shift
    fi
    shift
done
printf '%s' "${HG_TEST_BODY}"
printf '%b' "${hg_write_out//\%\{http_code\}/${HG_TEST_HTTP_STATUS}}"
exit "${HG_TEST_CURL_EXIT}"
EOF

cat >"${HG_TEST_DIR}/bin/lsof" <<'EOF'
#!/bin/bash
exit 0
EOF

cat >"${HG_TEST_DIR}/bin/go" <<'EOF'
#!/bin/bash
touch "${HG_TEST_GO_CALLED}"
exit 1
EOF
chmod +x "${HG_TEST_DIR}/bin/"*

hg_expect() {
    local hg_case="$1" hg_expected_exit="$2" hg_http_status="$3" hg_body="$4"
    local hg_exit=0 hg_expected_log="[INFO] crawler 已就绪，复用当前进程"
    if [[ "${hg_expected_exit}" == "1" ]]; then
        hg_expected_log="[ERROR] crawler 端口已占用但服务未就绪；不覆盖现有进程"
    fi
    SERVER_ENV=debug MLC_IM_MEDIA_ENABLED=false TMPDIR="${HG_TEST_DIR}" \
        PATH="${HG_TEST_DIR}/bin:${PATH}" HG_TEST_GO_CALLED="${HG_TEST_DIR}/go-called" \
        HG_TEST_HTTP_STATUS="${hg_http_status}" HG_TEST_BODY="${hg_body}" HG_TEST_CURL_EXIT="${5:-0}" \
        "${HG_SCRIPT_DIR}/ensure_debug_aux.sh" >"${HG_TEST_DIR}/output.log" 2>&1 || hg_exit=$?
    if [[ "${hg_exit}" != "${hg_expected_exit}" || -e "${HG_TEST_DIR}/go-called" ]] \
        || ! grep -Fq "${hg_expected_log}" "${HG_TEST_DIR}/output.log"; then
        cat "${HG_TEST_DIR}/output.log" >&2
        echo "[FAIL] ${hg_case} 预期退出码 ${hg_expected_exit}，实际 ${hg_exit}；不应尝试编译或启动新进程" >&2
        exit 1
    fi
}

HG_HEALTHY='{"code":200,"result":{"status":"healthy"}}'
hg_expect "缩进 JSON 可复用" 0 200 $'{\n "code": 200,\n "result": {\n  "status": "healthy"\n }\n}'
hg_expect "紧凑 JSON 可复用" 0 200 "${HG_HEALTHY}"
hg_expect "状态不在 result 中" 1 200 '{"code":200,"result":{"status":"unhealthy"},"other":{"status":"healthy"}}'
hg_expect "业务失败码" 1 200 '{"code":500,"result":{"status":"healthy"}}'
hg_expect "无效 JSON" 1 200 "${HG_HEALTHY} broken"
hg_expect "探针响应超长" 1 200 "${HG_HEALTHY}$(printf '%4096s' '')"
hg_expect "HTTP 重定向" 1 302 "${HG_HEALTHY}"
hg_expect "探针传输失败" 1 200 "${HG_HEALTHY}" 18

echo "[PASS] crawler 健康检查和端口占用保护通过"
