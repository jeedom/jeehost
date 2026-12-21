<?php
// Run as www-data, never on the host. Do not load core.inc.php or any plugin.
error_reporting(0);
$action = $argv[1];
function result($checks) {
    echo json_encode($checks, JSON_THROW_ON_ERROR);
    exit(0);
}
if ($action === 'idle') {
    if (is_file('core/class/fileLock.class.php')) {
        require 'core/class/fileLock.class.php';
        if (is_callable(['fileLock','isMaintenanceRunning']) && fileLock::isMaintenanceRunning()) exit(1);
    }
    foreach (glob('/proc/[0-9]*/cmdline') as $path) {
        $args = explode("\0", (string) @file_get_contents($path));
        foreach ($args as $arg) {
            if (preg_match('~(?:^|/)install/(backup|restore|update|install)\.php$~D', $arg)) exit(1);
        }
    }
    exit('IDLE');
}
if ($action === 'files') {
    $source = '/usr/src/jeedom/';
    $checks = ['core'=>'ok', 'image'=>'ok'];
    $version = static function ($path) {
        if (!is_file($path) || !is_readable($path)) return '';
        return trim((string)file_get_contents($path, false, null, 0, 129));
    };
    $installed = $version('core/config/version');
    $checks['image_core_version'] = $version($source.'core/config/version');
    if ($installed === '' || $checks['image_core_version'] === '') {
        $checks['image'] = 'different';
    } elseif ($installed !== $checks['image_core_version']) {
        $checks['image'] = 'version';
    }
    foreach (['composer.json','composer.lock'] as $name) {
        if (!is_file($name) || !is_readable($name) || !filesize($name)) {
            $checks['core']='error';
            $checks['core_issue']='composer';
            $checks['image']='different';
        } elseif ($checks['image']==='ok' && (!is_file($source.$name)
            || hash_file('sha256',$name) !== hash_file('sha256',$source.$name))) {
            $checks['image']='composer';
        }
    }
    foreach (['index.php','core/php/core.inc.php','core/php/jeeCron.php','core/class/jeedom.class.php','install/update.php'] as $name) {
        if (!is_file($name) || !is_readable($name) || !filesize($name)
            || ($checks['image']==='ok' && is_file($source.$name) && hash_file('sha256',$name)!==hash_file('sha256',$source.$name))) $checks['core']='error';
    }
    $config = 'core/config/common.config.php';
    if (!is_file($config) || !is_readable($config) || !filesize($config)) {
        $checks['core']='error';
        $checks['core_issue']='config';
    }
    if ($installed==='') {
        $checks['core']='error';
        $checks['core_issue']='version';
    }
    exec('php -r \'if (is_object(require "vendor/autoload.php")) echo "OK";\' 2>/dev/null', $output, $status);
    $checks['vendor'] = $status===0 && $output===['OK'] ? 'ok' : 'error';
    result($checks);
}
if ($action === 'services') {
    exec('curl -fsS --max-time 4 http://127.0.0.1/ -o /dev/null 2>/dev/null', $output, $status);
    $age=time()-(int) @filemtime('/run/jeedom/cron-heartbeat');
    $checks=['http'=>$status===0?'ok':'error','cron'=>$age>=0 && $age<180?'ok':'error','database'=>'error'];
}
try {
    require 'core/config/common.config.php';
    $d=$CONFIG['db'];
    $socket=$d['unix_socket'] ?? $d['socket'] ?? null;
    $dsn=$socket ? 'unix_socket='.$socket : 'host='.$d['host'].';port='.$d['port'];
    $db=new PDO('mysql:'.$dsn.';dbname='.$d['dbname'].';charset=utf8mb4',$d['username'],$d['password'],
        [PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION,PDO::ATTR_TIMEOUT=>4]);
    $db->exec("SET SESSION lock_wait_timeout=5, innodb_lock_wait_timeout=5");
    $marker="plugin='core' AND `key`='jeehost::rescuePlugins'";
    if ($action==='services') {
        $checks['database']='ok';
        $checks['tables']='error';
        $rows=$db->query("CHECK TABLE config, user, eqLogic, cmd, scenario QUICK")->fetchAll(PDO::FETCH_ASSOC);
        $ok=0;
        foreach ($rows as $row) {
            if ($row['Msg_type']==='error') result($checks);
            if ($row['Msg_type']==='status' && $row['Msg_text']==='OK') $ok++;
        }
        if ($ok===5) $checks['tables']='ok';
        $checks['plugins']=$db->query("SELECT 1 FROM config WHERE $marker")->fetchColumn()?'safe':'ok';
        result($checks);
    }
    // Never call a plugin's deactivation hooks during recovery. Save only
    // the previously active IDs and change the flags in one DB transaction.
    if (!in_array($action,['safe','normal'],true)) exit(1);
    if ($db->query("SELECT ENGINE FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='config'")->fetchColumn()!=='InnoDB') exit(1);
    $db->beginTransaction();
    $previous=$db->query("SELECT value FROM config WHERE $marker FOR UPDATE")->fetchColumn();
    $active="plugin<>'core' AND `key`='active' AND value='1'";
    if ($action==='safe') {
        if ($previous!==false) exit(1);
        $ids=$db->query("SELECT plugin FROM config WHERE $active FOR UPDATE")->fetchAll(PDO::FETCH_COLUMN);
        $db->prepare("INSERT INTO config (plugin,`key`,value) VALUES ('core','jeehost::rescuePlugins',?)")->execute([json_encode($ids,JSON_THROW_ON_ERROR)]);
        if ($db->exec("UPDATE config SET value='0' WHERE $active")!==count($ids)) exit(1);
    } else {
        if ($previous===false) exit(1);
        $ids=json_decode($previous,true,64,JSON_THROW_ON_ERROR);
        if (!is_array($ids)) exit(1);
        $activate=$db->prepare("UPDATE config SET value='1' WHERE plugin=? AND plugin<>'core' AND `key`='active' AND value='0'");
        foreach ($ids as $id) $activate->execute([$id]);
        $db->exec("DELETE FROM config WHERE $marker");
    }
    $db->commit();
    echo 'OK';
} catch (Throwable $e) {
    if ($action==='services') result($checks);
    exit(1);
}
