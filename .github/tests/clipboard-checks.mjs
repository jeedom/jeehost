import assert from 'node:assert/strict';

// Exercise the real button, then paste into a temporary field in the same modal.
// This catches a false "Copié" which only selected the source without copying it.
export async function checkSecretCopy(page, fieldID, buttonID) {
  const expected = await page.inputValue('#'+fieldID);
  await page.evaluate(() => {
    window.__clipboardTest = {exec:document.execCommand,descriptor:Object.getOwnPropertyDescriptor(navigator,'clipboard'),calls:[]};
    Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText() {
      window.__clipboardTest.calls.push('blocked-api');
      return Promise.reject(new DOMException('Blocked by browser policy','NotAllowedError'));
    }}});
  });
  try {
    await page.click('#'+buttonID);
    await page.waitForFunction(id=>document.getElementById(id).textContent==='Copié',buttonID);
    assert.deepEqual(await page.evaluate(()=>window.__clipboardTest.calls),[],'selection copy works even when writeText is exposed but denied');
    await page.evaluate(id=>{
      const field=document.getElementById(id),paste=document.createElement('textarea');
      paste.id='clipboard-paste-witness';field.closest('dialog').append(paste);paste.focus();
    },fieldID);
    await page.keyboard.press('Control+V');
    await page.waitForFunction(value=>document.getElementById('clipboard-paste-witness').value===value,expected);
    assert.equal(await page.inputValue('#clipboard-paste-witness'),expected,'the clipboard contains the complete secret');
    await page.locator('#clipboard-paste-witness').evaluate(node=>node.remove());

    for (const throws of [false,true]) {
      await page.evaluate(throws=>{
        document.execCommand=()=>{if(throws)throw new Error('Unsupported');return false;};
        navigator.clipboard.writeText=value=>{
          window.__clipboardTest.calls.push({value,active:navigator.userActivation.isActive});
          return Promise.resolve();
        };
      },throws);
      await page.click('#'+buttonID);
      await page.waitForFunction(id=>!document.getElementById(id).disabled,buttonID);
      assert.deepEqual(await page.evaluate(()=>window.__clipboardTest.calls.at(-1)),{value:expected,active:true},'modern copy is invoked during the click when selection copy fails');
      assert.equal(await page.textContent('#'+buttonID),'Copié');
    }

    await page.evaluate(()=>{
      document.execCommand=()=>false;
      navigator.clipboard.writeText=()=>Promise.reject(new DOMException('Blocked','NotAllowedError'));
    });
    await page.click('#'+buttonID);
    await page.waitForFunction(id=>document.getElementById(id).textContent.includes('Copie impossible'),buttonID);
    assert.deepEqual(await page.locator('#'+fieldID).evaluate(field=>[field.selectionStart,field.selectionEnd]),[0,expected.length],'manual fallback selects the complete secret and never claims success');
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'manual copy message fits the viewport');

    await page.evaluate(()=>{navigator.clipboard.writeText=()=>new Promise(resolve=>window.__clipboardTest.complete=resolve);});
    await page.click('#'+buttonID);
    assert.equal(await page.isDisabled('#'+buttonID),true);
    await page.evaluate(id=>{document.getElementById(id).value='';window.__clipboardTest.complete();},fieldID);
    await page.waitForFunction(id=>!document.getElementById(id).disabled,buttonID);
    assert.notEqual(await page.textContent('#'+buttonID),'Copié','a late result does not update a cleared secret');
    await page.locator('#'+fieldID).evaluate((field,value)=>{field.value=value;},expected);
  } finally {
    await page.evaluate(buttonID=>{
      const saved=window.__clipboardTest;
      document.execCommand=saved.exec;
      if(saved.descriptor)Object.defineProperty(navigator,'clipboard',saved.descriptor);
      else delete navigator.clipboard;
      delete window.__clipboardTest;
      const button=document.getElementById(buttonID);button.disabled=false;button.textContent='Copier';
      document.getElementById('clipboard-paste-witness')?.remove();
    },buttonID);
  }
}
