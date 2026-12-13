# 将 Git 子模块转换为普通目录并保留完整提交历史（操作命令与学习笔记）

本文档记录了将本仓库中的 `frontend` Git 子模块转换为普通目录、并完整保留其原有 307 条提交记录（含提交说明、作者、时间与分叉结构）的全过程命令及原理说明。

---

## 核心思路

采用 **`git filter-repo` + `git merge --allow-unrelated-histories`** 方案：

1. 在隔离的临时目录中，把子模块历史里所有文件的路径统一重写到 `frontend/` 子目录下。
2. 在父仓库中彻底移除子模块配置与 gitlink（并先做一次提交，避免后续合并产生目录与 gitlink 冲突）。
3. 将重写后的历史合并进父仓库，使 `git log -- frontend/` 和 `git blame` 能直接追溯每条原始提交说明。

> **为什么不用 `git subtree add`？**
> - `git subtree add`（不加 `--squash`）虽能保留原始 commit SHA，但子模块历史中的路径仍位于根目录，导致执行 `git log -- frontend/` 时只能看到一条合并提交。
> - `git filter-repo --to-subdirectory-filter frontend` 会重新计算子模块提交的 SHA，但 `git log -- frontend/`、`git log frontend/package.json` 和 `git blame` 在 CLI、IDE、GitHub 上都能无缝追踪全部历史。

---

## 一、转换前检查（只读诊断）

操作前先确认父仓库和子模块的分支状态、锁定提交、是否为浅克隆、可用工具以及 `.gitignore` 规则。

```bash
# 1. 查看父仓库状态、子模块状态、分支和最近提交
git --no-pager status
git --no-pager submodule status
git --no-pager branch -a
git --no-pager log -n 5 --oneline

# 2. 检查子模块状态、是否为浅克隆（必须是 false 才能保留完整历史）、提交总数
git -C frontend --no-pager status
git -C frontend rev-parse --is-shallow-repository
git -C frontend rev-list --count HEAD
git -C frontend --no-pager log -n 10 --oneline
git rev-parse --is-shallow-repository

# 3. 检查 Git 版本及工具是否安装
git --version
git subtree --help >/dev/null 2>&1 && echo "subtree: available" || echo "subtree: missing"
command -v git-filter-repo >/dev/null 2>&1 && echo "filter-repo: available" || echo "filter-repo: missing"

# 4. 检查本地配置、子模块 gitdir 指针与 .git/modules 目录
git --no-pager config --local --list
ls -la frontend/.git && cat frontend/.git
ls -la .git/modules/

# 5. 检查子模块所有引用（分支/标签）以及精确的提交与目录树哈希
git -C frontend --no-pager show-ref
git -C frontend rev-parse HEAD^{tree}   # 记录原目录树哈希，用于事后逐字节校验：151dddf3db2f8f4fbe75a0e0ed23dd7e777d35d0
git rev-parse HEAD:frontend            # 确认父仓库当前锁定的子模块提交：285911073d798d60e22b7c399b61002844db7b3e

# 6. 检查是否有未追踪/被忽略文件，以及父仓库与子模块的 .gitignore
git -C frontend --no-pager status --ignored
git --no-pager status --ignored
cat .gitignore
cat frontend/.gitignore
```

**本次检查发现的 3 个关键细节：**
- 父仓库处于 **detached HEAD** 状态（`6c0724a`，即 `tag: v1.6.11` / `origin/main`），需要先建本地分支再提交。
- 子模块的 `refs/heads/main`（`db5bd24`）比父仓库锁定的提交（`2859110` / `v1.6.11`）更新，必须明确指定锁定提交 `285911073d798d60e22b7c399b61002844db7b3e`，不能直接合入子模块的 `main`。
- 父仓库根目录 `.gitignore` 中包含 `frontend/` 规则，转为普通目录后必须移除，否则后续在 `frontend/` 下新增文件会被 Git 忽略。

---

## 二、在临时目录中重写子模块路径前缀

先在独立的临时目录执行 `git filter-repo`，校验无误后再改动父仓库，确保过程可逆且安全。

```bash
TMP_DIR="/root/.gemini/tmp/s-ui-v1-6-11-1/frontend-rewrite"
rm -rf "$TMP_DIR"

# 1. 从本地子模块元数据目录克隆到临时目录（--no-hardlinks 避免与原仓库共享对象硬链接）
git clone --quiet --no-hardlinks .git/modules/frontend "$TMP_DIR"

# 2. 基于父仓库锁定的精确提交创建专用分支 frontend-import
git -C "$TMP_DIR" checkout --quiet -B frontend-import 285911073d798d60e22b7c399b61002844db7b3e

# 3. 删除其他分支、远程引用与全部 tag，确保只重写 frontend-import 可达的 307 条提交
git -C "$TMP_DIR" for-each-ref --format='%(refname)' | grep -v '^refs/heads/frontend-import$' | xargs -r -n 1 git -C "$TMP_DIR" update-ref -d
git -C "$TMP_DIR" remote remove origin 2>/dev/null || true

# 4. 使用 git filter-repo 将历史中所有文件移动到 frontend/ 子目录下
git -C "$TMP_DIR" filter-repo --force --to-subdirectory-filter frontend

# 5. 校验提交数、目录树哈希、以及全部 307 条提交的作者/日期/提交说明完全一致
git -C "$TMP_DIR" rev-list --count frontend-import
git -C "$TMP_DIR" rev-parse frontend-import:frontend
diff -u <(git -C frontend log --format='%an|%ae|%ad|%s%n%b---END---' 285911073d798d60e22b7c399b61002844db7b3e) <(git -C "$TMP_DIR" log --format='%an|%ae|%ad|%s%n%b---END---' frontend-import) && echo "ALL 307 COMMIT MESSAGES AND METADATA IDENTICAL"
```

---

## 三、在父仓库创建分支并移除子模块

必须先移除 `frontend` 的 gitlink（mode `160000`）并提交，否则合并 `frontend/` 目录文件时会与 gitlink 发生冲突。

```bash
# 1. 基于 origin/main (6c0724a) 创建本地 main 分支，离开 detached HEAD
git checkout -b main --track origin/main

# 2. 注销子模块配置（从 .git/config 移除 submodule.frontend.* 并清空工作区 frontend/）
git submodule deinit -f frontend

# 3. 移除暂存区与工作区中的 frontend gitlink
git rm -f frontend

# 4. 删除 .gitmodules
# 注意：上一步 git rm -f frontend 会自动编辑并暂存 .gitmodules，因此需要加 -f 才能删除
git rm -f .gitmodules

# 5. 删除子模块本地仓库缓存及残留的 submodule.active 配置
rm -rf .git/modules/frontend
rmdir .git/modules 2>/dev/null || true
git config --local --unset-all submodule.active 2>/dev/null || true

# 6. 查看当前暂存状态
git --no-pager status --short
```

---

## 四、清理 `.gitignore` 并提交子模块移除

将根目录 `.gitignore` 中的 `frontend/` 规则删除（`frontend/.gitignore` 自身已包含 `node_modules` 和 `dist`，无需担心构建产物被误提交）。

```bash
# 移除根目录 .gitignore 中的 `frontend/` 这一行
# （本次通过编辑器直接编辑；若在命令行操作，可使用下面这句：）
# sed -i '/^frontend\/$/d' .gitignore

# 暂存 .gitignore 并创建第 1 条提交（移除子模块）
git add .gitignore
git commit -m "chore: remove frontend submodule before merging into repository"
```

---

## 五、拉取并合并重写后的 `frontend` 历史

```bash
TMP_DIR="/root/.gemini/tmp/s-ui-v1-6-11-1/frontend-rewrite"

# 1. 直接从临时目录拉取到 FETCH_HEAD
# --no-tags 至关重要：防止子模块的同名 tag（如 v1.6.11）覆盖或污染父仓库 tag
# 不添加临时 remote，也避免事后清理 remote
git fetch --no-tags "$TMP_DIR" frontend-import

# 2. 合并无关历史（创建第 2 条提交：合并提交）
git merge --allow-unrelated-histories -m "Merge frontend submodule history into frontend/ directory

Converted the frontend git submodule (https://github.com/alireza0/s-ui-frontend
at commit 285911073d798d60e22b7c399b61002844db7b3e / v1.6.11) into a regular
directory while preserving all 307 original commits and commit messages under
the frontend/ path prefix." FETCH_HEAD

# 3. 删除临时目录
rm -rf "$TMP_DIR"
```

---

## 六、转换后完整校验

```bash
# 1. 检查工作区干净且无任何残留子模块
git --no-pager status
git --no-pager submodule status
test ! -e .gitmodules && echo ".gitmodules: removed"
test ! -e frontend/.git && echo "frontend/.git: removed"
test ! -e .git/modules && echo ".git/modules: removed"
git --no-pager config --local --list

# 2. 校验目录树 SHA-1：必须与转换前记录的 151dddf3db2f8f4fbe75a0e0ed23dd7e777d35d0 完全一致
#    这从密码学上证明 frontend/ 下每个文件的内容、权限和结构与转换前一字不差
git rev-parse HEAD:frontend

# 3. 校验合并提交第二父分支上的提交总数（应为 307）
git rev-list --count HEAD^2

# 4. 校验 .gitignore 规则生效情况
git check-ignore -v frontend/new-file.ts     # 应无输出（返回非 0），表示新文件不会被忽略
git check-ignore -v frontend/node_modules    # 应命中 frontend/.gitignore:2:node_modules

# 5. 校验历史图、子目录日志与 git blame
git --no-pager log --oneline --graph -n 10
git --no-pager log --oneline -n 8 -- frontend/
git --no-pager blame -L 1,5 frontend/package.json

# 6. 校验父仓库原有 tag 未被覆盖
git rev-parse v1.6.11^{commit}               # 仍指向原父仓库提交 6c0724a2115c018aba905899acd70ad0f6bf03ad
```

---

## 常见避坑清单

| 坑点 | 原因 | 正确做法 |
| --- | --- | --- |
| 合并了错误的子模块版本 | 子模块的 `main` 分支可能领先于父仓库锁定的 gitlink 提交 | 用 `git rev-parse HEAD:<submodule>` 取父仓库精确锁定的 SHA |
| 父仓库同名 tag 被污染 | 子模块通常有与父仓库同名的版本 tag（如 `v1.6.11`） | 拉取历史时务必加 `--no-tags`，并在临时仓库先清空 tag |
| `git rm .gitmodules` 报错 | `git rm -f <submodule>` 会自动改写并暂存 `.gitmodules` | 使用 `git rm -f .gitmodules` 强制移除 |
| 转换后新建文件无法 `git add` | 父仓库 `.gitignore` 可能残留 `<submodule>/` 忽略项 | 检查并清理父仓库 `.gitignore`，并用 `git check-ignore -v` 验证 |
| 残留 `.git/modules/<name>` | `git submodule deinit` 和 `git rm` 不会删除 `.git/modules/` 缓存 | 手动 `rm -rf .git/modules/<name>` 并清理空目录 |
