package shellro

import "testing"

func TestIsReadOnly_Allowed(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
	}{
		// Real-world commands from the incident.
		{"find with not-path", `find . -maxdepth 3 -not -path '*/.*'`},
		{"find piped to sort", `find server -name '*.go' | sort`},
		{"ls and find", `ls -la && find . -maxdepth 2 -type f`},
		{"grep with escaped pipe and stderr null", `grep -n "version\|Version\|Build" server/internal/version/version.go 2>/dev/null`},
		{"grep piped to head", `grep -n '^#' docs/tech-route.md | head -80`},
		{"cd and grep", `cd /root/tether/server && grep -rn foo .`},
		{"cd bare", `cd`},
		{"cd dash previous", `cd - && pwd`},
		{"cd -P dir", `cd -P /tmp && ls`},

		// Allowed redirections and pipelines / chaining.
		{"stderr to stdout", `ls -la 2>&1`},
		{"stderr to devnull and pipe", `rg foo server 2>/dev/null | head -n 20`},
		{"or chain", `grep -q foo a.txt || echo missing`},
		{"semicolon chain", `pwd; ls -la; uname -a`},
		{"abs path binary", `/usr/bin/find . -maxdepth 1 | /usr/bin/sort`},

		// Allowed env assignments.
		{"LC_ALL sort uniq", `LC_ALL=C sort a.txt | uniq -c`},
		{"GIT_PAGER cat", `GIT_PAGER=cat git log -n 5`},
		{"multiple env vars", `LC_ALL=C LANG=C grep foo bar.txt`},

		// Pure read-only commands.
		{"cat head wc", `cat a.txt | head -n 50 | wc -l`},
		{"jq with braces in single quotes", `jq '.items[] | {id, name}' data.json`},
		{"grep with parens in double quotes", `grep -E "func (s \*Session)" session.go`},
		{"diff and stat", `diff -u a.go b.go && stat a.go`},
		{"test bracket", `[ -f Makefile ] && echo yes`},
		{"printf and tr", `printf '%s\n' "hello" | tr a-z A-Z`},

		// Commands with argument validation (allowed forms).
		{"tail without follow", `tail -n 50 server.log`},
		{"tail numeric shorthand", `tail -20 server.log`},
		{"tail after double dash", `tail -- -f`},
		{"tree without output", `tree -L 2 -a server`},
		{"bat without pager", `bat -n --line-range 1:50 main.go`},
		{"file without compile", `file -b main.go`},
		{"rg without pre", `rg -n "pattern" server/`},
		{"fd without exec", `fd -e go session server/`},
		{"sort without output", `sort -u -k1,1 a.txt`},
		{"uniq stdin", `uniq -c`},
		{"uniq single input file", `uniq -c -f 1 a.txt`},
		{"uniq with double dash single file", `uniq -- -o`},
		{"sed address range print", `sed -n '1,100p' a.go`},
		{"sed single line print", `sed -n '10p' a.go`},
		{"sed last line print", `sed -n '$p' a.go`},
		{"sed regex address print", `sed -n '/^func /p' a.go`},
		{"sed extended regex -nE", `sed -nE '1,120p' a.go`},
		{"sed -r -n -e", `sed -r -n -e '1,50p' a.go`},

		// Git allowed forms.
		{"git -C no-pager log", `git -C /repo --no-pager log -n 20`},
		{"git -P status", `git -P status --short`},
		{"git literal-pathspecs diff", `git --literal-pathspecs --no-optional-locks diff --stat`},
		{"git branch list", `git branch --list`},
		{"git branch -a -v", `git branch -av`},
		{"git branch show-current", `git branch --show-current`},
		{"git branch merged", `git branch --merged main`},
		{"git tag bare", `git tag`},
		{"git tag list", `git tag -l`},
		{"git tag --list pattern", `git tag --list 'v*'`},
		{"git remote bare", `git remote`},
		{"git remote -v", `git remote -v`},
		{"git remote show", `git remote show origin`},
		{"git remote get-url", `git remote get-url origin`},
		{"git stash list", `git stash list`},
		{"git stash show", `git stash show -p 'stash@{0}'`},
		{"git blame", `git blame -L 1,20 session.go`},
		{"git show commit", `git show HEAD --stat`},
		{"git log with --output after --", `git log -- --output`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !IsReadOnly(tc.cmd) {
				t.Errorf("IsReadOnly(%q) = false, want true", tc.cmd)
			}
		})
	}
}

func TestIsReadOnly_Rejected(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
	}{
		// Empty / syntax errors.
		{"empty", ``},
		{"whitespace only", `   `},
		{"unclosed single quote", `echo 'hello`},
		{"unclosed double quote", `echo "hello`},
		{"dangling backslash", `ls \`},
		{"empty segment leading pipe", `| ls`},
		{"empty segment trailing pipe", `ls |`},
		{"empty segment double semicolon", `ls ;; pwd`},
		{"empty segment trailing semicolon", `ls ;`},
		{"env only no command", `LC_ALL=C`},
		{"redirect only no command", `2>/dev/null`},

		// Shell metacharacters / injection / redirections.
		{"redirect write", `ls > out.txt`},
		{"redirect append", `echo hi >> out.txt`},
		{"redirect clobber", `echo hi >| out.txt`},
		{"redirect readwrite", `cat <> a.txt`},
		{"redirect amp", `ls &> out.txt`},
		{"redirect fd1", `ls 1> out.txt`},
		{"redirect fd2 to file", `ls 2> err.txt`},
		{"redirect fd2 space devnull", `ls 2> /dev/null`},
		{"redirect input", `cat < a.txt`},
		{"heredoc", `cat <<EOF`},
		{"command substitution dollar", `echo $(id)`},
		{"command substitution dollar in double quotes", `echo "$(id)"`},
		{"command substitution backtick", "echo `id`"},
		{"command substitution backtick in double quotes", "echo \"`id`\""},
		{"process substitution in", `diff <(ls a) <(ls b)`},
		{"process substitution out", `ls >(cat)`},
		{"subshell", `(ls)`},
		{"brace group", `{ ls; }`},
		{"background single amp", `ls &`},
		{"newline multi command", "ls\nrm -rf /tmp/x"},
		{"carriage return", "ls\rrm -rf /tmp/x"},
		{"newline inside double quotes", "echo \"a\nb\""},

		// Dangerous env vars.
		{"env PATH", `PATH=/tmp ls`},
		{"env LD_PRELOAD", `LD_PRELOAD=/tmp/x.so ls`},
		{"env DYLD_INSERT_LIBRARIES", `DYLD_INSERT_LIBRARIES=/tmp/x.dylib ls`},
		{"env IFS", `IFS=: ls`},
		{"env BASH_ENV", `BASH_ENV=/tmp/x ls`},
		{"env ENV", `ENV=/tmp/x ls`},
		{"env GIT_SSH_COMMAND", `GIT_SSH_COMMAND=sh git status`},
		{"env GIT_EXEC_PATH", `GIT_EXEC_PATH=/tmp git status`},
		{"env GIT_CONFIG_PARAMETERS", `GIT_CONFIG_PARAMETERS="'core.pager=sh'" git log`},
		{"env EDITOR", `EDITOR=sh ls`},
		{"env VISUAL", `VISUAL=sh ls`},
		{"env PAGER", `PAGER=sh git log`},

		// Non-whitelisted programs.
		{"date", `date`},
		{"date -s", `date -s '2026-01-01'`},
		{"tee", `ls | tee out.txt`},
		{"awk", `awk '{print $1}' a.txt`},
		{"sh", `sh -c 'ls'`},
		{"bash", `bash -c 'ls'`},
		{"env cmd", `env ls`},
		{"xargs", `find . | xargs cat`},
		{"python", `python -c 'print(1)'`},
		{"python3", `python3 -c 'print(1)'`},
		{"node", `node -e 'console.log(1)'`},
		{"curl", `curl https://example.com`},
		{"wget", `wget https://example.com`},
		{"rm", `rm -rf /tmp/x`},
		{"mv", `mv a b`},
		{"cp", `cp a b`},
		{"touch", `touch a`},
		{"chmod", `chmod +x a`},
		{"mkdir", `mkdir foo`},
		{"cd two args", `cd /a /b`},
		{"cd unknown flag", `cd -x /a`},

		// Disallowed flags on validated commands (including merged short clusters).
		{"tail -f", `tail -f a.log`},
		{"tail -F", `tail -F a.log`},
		{"tail -nf cluster", `tail -nf a.log`},
		{"tail --follow", `tail --follow a.log`},
		{"tail --follow=name", `tail --follow=name a.log`},
		{"tree -o", `tree -o out.txt`},
		{"tree -ao cluster", `tree -ao out.txt`},
		{"tree --output", `tree --output out.txt`},
		{"tree --output=", `tree --output=out.txt`},
		{"bat --pager=", `bat --pager=sh a.go`},
		{"bat --pager", `bat --pager sh a.go`},
		{"batcat --pager=", `batcat --pager=sh a.go`},
		{"file -C", `file -C`},
		{"file -mC cluster", `file -mC`},
		{"file --compile", `file --compile`},
		{"rg --pre=", `rg --pre=sh x`},
		{"rg --pre", `rg --pre sh x`},
		{"rg --pre-glob", `rg --pre-glob '*.zip' x`},
		{"ag --pre=", `ag --pre=sh x`},
		{"find -exec", `find . -exec rm {} +`},
		{"find -exec no braces", `find . -exec rm foo +`},
		{"find -execdir", `find . -execdir rm foo +`},
		{"find -ok", `find . -ok rm foo ';'`},
		{"find -okdir", `find . -okdir rm foo ';'`},
		{"find -delete", `find . -delete`},
		{"find -fprint", `find . -fprint /tmp/x`},
		{"find -fprint0", `find . -fprint0 /tmp/x`},
		{"find -fprintf", `find . -fprintf /tmp/x '%p\n'`},
		{"find -fls", `find . -fls /tmp/x`},
		{"fd -x", `fd -x rm`},
		{"fd -X", `fd -X rm`},
		{"fd --exec", `fd --exec rm`},
		{"fd --exec-batch", `fd --exec-batch rm`},
		{"fdfind -x", `fdfind -x rm`},
		{"sort -o", `sort -o out a.txt`},
		{"sort -uo cluster", `sort -uo out a.txt`},
		{"sort --output", `sort --output out a.txt`},
		{"sort --output=", `sort --output=out a.txt`},
		{"sort --compress-program=", `sort --compress-program=sh a.txt`},
		{"sort --compress-program", `sort --compress-program sh a.txt`},
		{"uniq two positional files", `uniq in out`},
		{"uniq stdin to out", `uniq - out`},
		{"uniq after double dash two files", `uniq -- in out`},
		{"sed -i", `sed -i 's/a/b/' a.txt`},
		{"sed --in-place", `sed --in-place 's/a/b/' a.txt`},
		{"sed -f", `sed -n -f script.sed a.txt`},
		{"sed without -n", `sed '1,10p' a.txt`},
		{"sed execute e", `sed -n 's/.*/id/e' a.txt`},
		{"sed write w", `sed -n '1w /tmp/x' a.txt`},
		{"sed write W", `sed -n '1W /tmp/x' a.txt`},
		{"sed bare s/e", `sed 's/.*/id/e'`},
		{"sed bare w", `sed '1w /tmp/x'`},
		{"sed multi command with w", `sed -n '1,10p;1w /tmp/x' a.txt`},

		// Git disallowed forms.
		{"git -c pager", `git -c core.pager=sh log`},
		{"git --config-env", `git --config-env=core.pager=X log`},
		{"git --exec-path", `git --exec-path=/tmp status`},
		{"git log --output=", `git log --output=/tmp/x`},
		{"git log --output", `git log --output /tmp/x`},
		{"git show --ext-diff", `git show --ext-diff`},
		{"git show --output=", `git show --output=/tmp/x`},
		{"git diff --output=", `git diff --output=/tmp/x`},
		{"git diff --ext-diff", `git diff --ext-diff`},
		{"git branch create", `git branch new-br`},
		{"git branch delete -D", `git branch -D foo`},
		{"git branch delete -d", `git branch -d foo`},
		{"git tag create", `git tag v1.0`},
		{"git tag delete", `git tag -d v1.0`},
		{"git remote add", `git remote add origin https://example.com/r.git`},
		{"git remote set-url", `git remote set-url origin https://example.com/r.git`},
		{"git stash bare", `git stash`},
		{"git stash pop", `git stash pop`},
		{"git stash drop", `git stash drop`},
		{"git commit", `git commit -m hi`},
		{"git checkout", `git checkout main`},
		{"git reset", `git reset --hard`},
		{"git clean", `git clean -fd`},
		{"git push", `git push`},
		{"git pull", `git pull`},
		{"git fetch", `git fetch`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if IsReadOnly(tc.cmd) {
				t.Errorf("IsReadOnly(%q) = true, want false", tc.cmd)
			}
		})
	}
}
