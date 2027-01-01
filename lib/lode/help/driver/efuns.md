# Efuns

Efuns are the functions the driver gives your Lua code. They are globals: you
call them with no `require`. They run on the game loop and never block.

- **Output:** `send`, `prompt`, `escape`, `gmcp`, `kick`.
- **Client:** `get_option`, `set_option`, `peer_address`, `bind_connection`,
  `set_idle_timeout`, `read_secret`.
- **Objects:** `clone_object`, `get_object`, `find_object`, `destruct`,
  `move_object`, `environment`, `all_inventory`, `objectp`, `object_name`,
  `update`, `inherit`, `load_object`.
- **Saving:** `save_object`, `restore_object`, `list_objects`.
- **Time:** `call_out`, `remove_call_out`, `remove_call_outs`, `time`.
- **Text files and folders:** `read_text`, `list_text`, `list_programs`,
  `list_dirs`.
- **Services, off unless the operator turns them on:** `http_request`,
  `llm_complete`, `decide`, `idp_*`.
- **Other:** `log`, `json_decode`, `digest`, `random_secret`, `metric_*`.

Slow work (saving, HTTP, models) returns at once and calls a method of yours
later. An efun that fails raises a Lua error. Catch it with `pcall`.

Every efun, with its arguments, results and errors, is in
`doc/contracts/efuns.md`. Editor stubs are in `lib/stubs/efuns.lua`.
