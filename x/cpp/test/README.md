# x/cpp 测试

本目录是 C/C++ 支持的三层测试与 e2e 测试。测试按流水线层拆分为独立子包，用例源码统一放在
`x/cpp/testdata`，测试代码只负责执行与断言。

## 目录结构

| 目录 | 覆盖范围 |
| --- | --- |
| `parser/` | tree-sitter 解析器（源码读取、换行归一化、语法恢复） |
| `preproc/` | 宏投影、条件编译、宏索引、等长改写 |
| `collector/` | 元素收集（C / C++、回归样例、条件编译双树、展示字段） |
| `binder/` | 符号绑定 |
| `resolver/` | 符号解析 |
| `extractor/` | 关系提取 |
| `linker/` | 声明/定义连接 |
| `context/` | 语言上下文 |
| `helper/` | 纯函数辅助（类型文本、函数指针签名等） |
| `e2e/` | 全量五阶段流水线与 golden 对比 |

包名统一为 `<目录名>_test`；共享辅助位于 `x/cpp/test/testsupport.go`（包名
`testsupport`），测试文件通过 `testsupport.` 调用。

## 用例组织

- **分析类用例**（需要 Collector/Resolver/Extractor 等完整流水线）：放在
  `x/cpp/testdata/<layer>/<case>/`，一个用例一个目录，目录内可包含多个源文件与
  头文件。测试使用：

  ```go
  gc := testsupport.RunCollectionDir(t, "collector/my_case")
  gc, rels := testsupport.RunExtractionDir(t, "extractor/my_case")
  paths := testsupport.ResolveTree(t, "parser/my_case") // 需要自定义流水线时
  ```

- **纯函数用例**（helper / preproc 文本变换）：输入与期望放在
  `x/cpp/testdata/<layer>/<case>/` 下的 `.cpp`、`.txt`、`.json` 文件，
  通过 `testsupport.ReadBytes` / `ReadString` 读取：

  ```go
  src := testsupport.ReadBytes(t, "preproc/my_case/input.cpp")
  want := testsupport.ReadBytes(t, "helper/my_case/want.txt")
  ```

- **e2e golden**：`x/cpp/testdata` 下的源文件会被全量扫描，新增用例会进入
  `baseline.golden.jsonl`。golden 本地用 `-update` 重新生成，默认不提交。

测试代码中不得出现内联的 C/C++ 源码字面量（`` const src = `...` ``、
`[]byte("void f() ...")`、`writeFixture(...)` 等）。CI 通过
`scripts/check-cpp-test-fixtures.sh` 检查。

## 运行

```bash
go test ./x/cpp/... -count=1        # 全量
go test ./x/cpp/test/preproc/ -count=1
go test ./x/cpp/test/e2e/ -run TestE2EGolden -update   # 本地重生成 golden
```
